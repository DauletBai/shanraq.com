package jettmpl_test

import (
	"bytes"
	template "shanraq.com/jettmpl/layout"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	shnrq "shanraq.com"
	"shanraq.com/jettmpl"
)

func TestTextOnly(t *testing.T) {
	for _, src := range []string{"", "plain", "{{.}}", "{{.a}}", "{{.X | html}}", "{{.X}}{{end}}", "{{.X", "{{.X}}}}",
		"<p>{{.X}}</div>", "<p>{{.X}}", "</h1>{{.X}}", "<p class='x'>{{.X}}</p>", "<{{.Tag}}>", "<div {{.X}}>",
		"<script>{{.X}}</script>", "<a href='{{.URL}}'>a</a>", "<!--{{.X}}-->", "<style>{{.X}}</style>",
		"<svg>{{.X}}</svg>", "<textarea>{{.X}}</textarea>", "{{.X}}\xff", "{{.X}}\x00", strings.Repeat("{{.X}}", 65),
		strings.Repeat("x", 65536) + "{{.X}}"} {
		if _, err := jettmpl.Compile(src); err == nil {
			t.Fatalf("accepted %.80q", src)
		}
	}
}

func TestPageBounds(t *testing.T) {
	p := jettmpl.MustCompile("<p>{{.Title}}</p>")
	if got := p.Reply(strings.Repeat("x", 65536-7)); got.Status != 200 || len(got.Body) != 65536 {
		t.Fatal(got.Status)
	}
	for _, r := range []shnrq.Reply{p.Reply(), p.Reply("a", "b"), p.Reply("\xff"), p.Live(strings.Repeat("x", 65536-7)), p.Reply(strings.Repeat("x", 65536-6)), p.Reply(strings.Repeat("&", 14000)), new(jettmpl.Page).Reply()} {
		if r.Status != 500 || string(r.Body) != `{"error":"internal_error"}` {
			t.Fatal(r.Status, len(r.Body))
		}
	}
}

func TestPageConcurrency(t *testing.T) {
	p := jettmpl.MustCompile("<p>{{.B}} {{.A}} {{.B}}</p>")
	p.Fields()[0] = "mutated"
	if !slices.Equal(p.Fields(), []string{"B", "A"}) {
		t.Fatal(p.Fields())
	}
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			text := strings.Repeat("x", i)
			reply := p.Reply(text, "<")
			if string(reply.Body) != "<p>"+text+" &lt; "+text+"</p>" {
				t.Error("unexpected output")
				return
			}
			reply.Body[0] = '!'
			live := string(p.Live(text, "<").Body)
			if strings.Count(live, `<span data-jet="B">`+text+"</span>") != 2 || !strings.Contains(live, `<span data-jet="A">&lt;</span>`) || !strings.Contains(live, `src="/static/tmpl.js"`) {
				t.Error(live)
			}
		})
	}
	wg.Wait()
}

func FuzzTextEquivalence(f *testing.F) {
	const source = "<h1>{{.Text}}</h1><p>{{.Text}}</p>"
	p := jettmpl.MustCompile(source)
	ref := template.Must(template.New("text").Parse(source))
	var ascii []byte
	for i := range 128 {
		ascii = append(ascii, byte(i))
	}
	f.Add(string(ascii))
	f.Add("abc <&> \xff")
	field := jettmpl.MustBinding("Text")
	f.Add("Кітап + кітап <a> \u2028&")
	f.Add("</span><script>hi</script>")
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 4096 {
			return
		}
		if !utf8.ValidString(value) {
			b := jettmpl.NewBuilder(true, 0)
			b.BoundText(field, value)
			if b.Finish().Status != 500 {
				t.Fatal("accepted malformed UTF-8")
			}
		}
		value = strings.ToValidUTF8(value, "\uFFFD")
		var want bytes.Buffer
		if err := ref.Execute(&want, struct{ Text string }{value}); err != nil {
			t.Fatal(err)
		}
		builder := jettmpl.NewBuilder(false, 0)
		builder.Static(jettmpl.MustLiteral("<h1>"))
		builder.Text("Text", value)
		builder.Static(jettmpl.MustLiteral("</h1><p>"))
		builder.Text("Text", value)
		builder.Static(jettmpl.MustLiteral("</p>"))
		if r := builder.Finish(); r.Status != 200 || !bytes.Equal(r.Body, want.Bytes()) {
			t.Fatal("builder mismatch")
		}
		dst := bytes.Repeat([]byte("!"), 4096)
		if got := p.ReplyInto(dst, value); got.Status != 200 || !bytes.Equal(got.Body, want.Bytes()) || cap(got.Body) != want.Len() {
			t.Fatal("borrowed page mismatch")
		}
		if got := p.LiveInto(dst, value); got.Status != 200 || !bytes.Equal(got.Body, p.Live(value).Body) || cap(got.Body) != len(got.Body) {
			t.Fatal("borrowed live page mismatch")
		}
		r := p.Reply(value)
		if r.Status != 200 || !bytes.Equal(r.Body, want.Bytes()) {
			t.Fatalf("got %q want %q", r.Body, want.Bytes())
		}
	})
}
