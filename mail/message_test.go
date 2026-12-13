package mail

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"testing/fstest"
)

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
