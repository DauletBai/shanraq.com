package mail

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHTMLMailContexts(t *testing.T) {
	files := fstest.MapFS{
		"en.txt":  {Data: []byte(`{{define "subject"}}Welcome{{end}}Welcome`)},
		"en.html": {Data: []byte(`<a href="{{.URL}}" title="{{.Name}}">{{.Name}}</a>`)},
	}
	set, err := Parse[map[string]string](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	const escaped = `A &amp; &#34;B&#34; &lt;go&gt;`
	for _, tc := range []struct{ url, want string }{
		{"https://example.test/?x=1&y=2", "https://example.test/?x=1&amp;y=2"},
		{"javascript:alert(1)", "#ZgotmplZ"},
	} {
		got, err := set.Render("en", map[string]string{"URL": tc.url, "Name": `A & "B" <go>`})
		want := `<a href="` + tc.want + `" title="` + escaped + `">` + escaped + `</a>`
		if err != nil || got.HTML != want {
			t.Errorf("URL %q: got %q, want %q, err %v", tc.url, got.HTML, want, err)
		}
	}
	if got, err := set.Render("en", map[string]string{"URL": "https://example.test/"}); err == nil || got != (Content{}) {
		t.Errorf("missing name returned partial message or no error: %+v, %v", got, err)
	}
}

func TestNativeMail(t *testing.T) {
	type data struct{ Name, URL string }
	files := fstest.MapFS{
		"en.txt":  {Data: []byte(`{{define "subject"}}Hello{{end}}Hello {{.Name}}`)},
		"en.html": {Data: []byte(`<a href="{{.URL}}" title="{{.Name}}">{{.Name}}</a>`)},
		"kk.txt":  {Data: []byte(`{{define "subject"}}Сәлем{{end}}Сәлем {{.Name}}`)},
		"kk.html": {Data: []byte(`<p>Сәлем, {{.Name}}</p>`)},
	}
	native, err := ParseNative[data](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := Parse[data](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"kk_KZ", "fr", "en"} {
		for _, link := range []string{"https://example.test/?a=1&b=2", "javascript:bad", "mailto:user@example.test"} {
			v := data{`Абaй & "Go"`, link}
			got, err := native.Render(locale, v)
			want, refErr := ref.Render(locale, v)
			if err != nil || refErr != nil || got != want {
				t.Fatalf("%s: %+v %v, want %+v %v", locale, got, err, want, refErr)
			}
		}
	}
	if got, err := native.Render("en", data{"private", strings.Repeat("x", 65537)}); err == nil || got != (Content{}) {
		t.Fatal("partial message")
	}
	files["kk.html"].Data = []byte(`<style>{{.Name}}</style>`)
	if _, err := ParseNative[data](files, "en"); err == nil || !strings.Contains(err.Error(), "kk.html") {
		t.Fatal(err)
	}
}

func BenchmarkNotification(b *testing.B) {
	type data struct{ Name, URL string }
	files := fstest.MapFS{
		"en.txt":  {Data: []byte(`{{define "subject"}}Your book{{end}}Hello {{.Name}}! {{.URL}}`)},
		"en.html": {Data: []byte(`<main><h1>Your book</h1><p>Hello {{.Name}}!</p><a href="{{.URL}}">View</a></main>`)},
	}
	standard, err := Parse[data](files, "en")
	if err != nil {
		b.Fatal(err)
	}
	native, err := ParseNative[data](files, "en")
	if err != nil {
		b.Fatal(err)
	}
	v := data{"Абай & Go", "https://example.test/books/1?lang=kk&view=full"}
	want, err := standard.Render("en", v)
	if err != nil {
		b.Fatal(err)
	}
	run := func(b *testing.B, set *Templates[data]) {
		b.ReportAllocs()
		for b.Loop() {
			got, err := set.Render("en", v)
			if err != nil || got != want {
				b.Fatalf("got %+v %v, want %+v", got, err, want)
			}
		}
	}
	b.Run("Standard", func(b *testing.B) { run(b, standard) })
	b.Run("Native", func(b *testing.B) { run(b, native) })
}

func TestTranslationsAndMIME(t *testing.T) {
	files := fstest.MapFS{
		"en.txt":  {Data: []byte(`{{define "subject"}}Hello {{.Name}}{{end}}Text {{.Name}}`)},
		"en.html": {Data: []byte(`<b>{{.Name}}</b>`)},
		"kk.txt":  {Data: []byte(`{{define "subject"}}Сәлем, {{.Name}}{{end}}Хабарлама {{.Name}}`)},
		"kk.html": {Data: []byte(`<p>{{.Name}}</p>`)},
	}
	type data struct{ Name string }
	templates, err := Parse[data](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	value := data{"A & B <script>"}
	c, err := templates.Render("kk-KZ", value)
	if err != nil || c.Subject != "Сәлем, "+value.Name || c.HTML != "<p>A &amp; B &lt;script&gt;</p>" {
		t.Fatal(c, err)
	}
	fallback, err := templates.Render("fr", value)
	if err != nil || fallback.Subject != "Hello "+value.Name {
		t.Fatal("bad fallback")
	}
	if _, err = templates.Render("en", data{"hello\r\nBcc: x@example.test"}); err == nil {
		t.Fatal("accepted multiline subject")
	}
	var out bytes.Buffer
	c.Subject = strings.Repeat("Қазақша ", 10) + "хабарлама"
	if err = (Message{"sam@example.test", c}).Encode(&out, "sender@example.test"); err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(&out)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || decoded != c.Subject {
		t.Fatal(decoded, err)
	}
	typ, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/alternative" {
		t.Fatal(typ, err)
	}
	reader := multipart.NewReader(msg.Body, params["boundary"])
	for _, want := range []string{c.Text, c.HTML} {
		part, err := reader.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(part)
		if err != nil || string(got) != want {
			t.Fatal(string(got), err)
		}
	}
	if _, err := reader.NextPart(); err != io.EOF {
		t.Fatal("extra part")
	}
	delete(files, "kk.html")
	if _, err := Parse[data](files, "en"); err == nil {
		t.Fatal("accepted missing HTML")
	}
}

func TestPlainMail(t *testing.T) {
	var out bytes.Buffer
	msg := Message{To: "sam@example.test", Content: Content{Subject: "Test", Text: "Text"}}
	if err := msg.Encode(&out, "sender@example.test"); err != nil || !strings.HasSuffix(out.String(), "\r\n\r\nText") {
		t.Fatal(err)
	}
	for _, to := range []string{"", "a@example.test\nCc: b@example.test", "sam@example.test, other@example.test"} {
		msg.To = to
		if msg.Encode(io.Discard, "sender@example.test") == nil {
			t.Fatal("invalid recipient")
		}
	}
}

func TestInvalidTranslations(t *testing.T) {
	for _, tc := range []struct{ name, file, source string }{
		{"empty locale", ".txt", "text"},
		{"duplicate text", "EN.txt", "duplicate"},
		{"duplicate HTML", "EN.html", "duplicate"},
		{"malformed text", "en.txt", "{{"},
		{"malformed HTML", "en.html", "{{"},
		{"missing subject", "en.txt", "body only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{
				"en.txt":  {Data: []byte(`{{define "subject"}}News{{end}}Text`)},
				"en.html": {Data: []byte("Hello")},
			}
			files[tc.file] = &fstest.MapFile{Data: []byte(tc.source)}
			if _, err := Parse[any](files, "en"); err == nil {
				t.Fatal("accepted invalid translation")
			}
		})
	}
	if _, err := Parse[any](fstest.MapFS{"README": {}}, "en"); err == nil {
		t.Fatal("missing fallback")
	}
}

func TestRenderRequiresAllFields(t *testing.T) {
	files := fstest.MapFS{
		"pt_BR.txt":  {Data: []byte(`{{define "subject"}}{{.Title}}{{end}}{{.Body}}`)},
		"pt-BR.html": {Data: []byte(`<p>{{.HTML}}</p>`)},
	}
	templates, err := Parse[map[string]string](files, "PT-br")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Title", "Body", "HTML"} {
		data := map[string]string{"Title": "News", "Body": "Text", "HTML": "Text"}
		delete(data, key)
		if got, err := templates.Render("PT_br", data); err == nil || got != (Content{}) {
			t.Fatalf("missing %s: %+v, %v", key, got, err)
		}
	}
}

// limitedWriter fails once the output exceeds its byte budget.
type limitedWriter int

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := min(len(p), int(*w))
	*w -= limitedWriter(n)
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func TestEncodePropagatesWriteErrors(t *testing.T) {
	const from = "sender@example.test"
	msg := Message{To: "sam@example.test", Content: Content{Subject: "News", Text: strings.Repeat("hello ", 30)}}
	for _, html := range []string{"", "<p>News</p>"} {
		msg.HTML = html
		var buf bytes.Buffer
		if err := msg.Encode(&buf, from); err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"From:", "Content-Type:", "Content-Transfer-Encoding:", "hello "} {
			budget := limitedWriter(strings.Index(buf.String(), marker))
			if budget < 0 {
				t.Fatal("missing " + marker)
			}
			if err := msg.Encode(&budget, from); !errors.Is(err, io.ErrShortWrite) {
				t.Fatalf("failure at %q: %v", marker, err)
			}
		}
	}
}

func TestNotificationWorkspaceIsolation(t *testing.T) {
	type fields struct{ Name string }
	files := fstest.MapFS{
		"en.txt":  {Data: []byte(`{{define "subject"}}Message{{end}}Hi {{.Name}}`)},
		"en.html": {Data: []byte(`<p>{{.Name}}</p>`)},
	}
	for _, parse := range []func(fs.FS, string) (*Templates[fields], error){ParseNative[fields], Parse[fields]} {
		set, err := parse(files, "en")
		if err != nil {
			t.Fatal(err)
		}
		for i := range 8 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				var saved []Content
				for _, n := range []int{20, 400, 5000, 1} {
					name := strings.Repeat(string(rune('A'+i)), n)
					got, err := set.Render("en", fields{name})
					if err != nil || got.Subject != "Message" || got.Text != "Hi "+name || got.HTML != "<p>"+name+"</p>" {
						t.Fatal("incorrect output", n, err)
					}
					saved = append(saved, got)
					if bad, err := set.Render("en", fields{"private\x00data"}); err == nil || bad != (Content{}) {
						t.Fatal("unvalidated content")
					}
				}
				for j, n := range []int{20, 400, 5000, 1} {
					name := strings.Repeat(string(rune('A'+i)), n)
					if saved[j].Text != "Hi "+name || saved[j].HTML != "<p>"+name+"</p>" {
						t.Fatal("retained message changed")
					}
				}
			})
		}
	}
}
