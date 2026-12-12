package mail

import (
	"bytes"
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
