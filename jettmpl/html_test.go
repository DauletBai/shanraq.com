package jettmpl_test

import (
	"bytes"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"

	"shanraq.com/jettmpl"
)

type notice struct{ Name, URL string }

const linkPage = `<a href="{{.URL}}" title="{{.Name}}" aria-label="{{.Name}}">{{.Name}}</a>`

func TestHTMLContexts(t *testing.T) {
	h, err := jettmpl.CompileHTML[notice](linkPage)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"javascript:alert(1)", "JaVaScript:foo", "data:text/html,hi", "//host", "/\\host", "https:/", "http:///host", " java\nscript:bad", "mailto:", "javascript&colon;foo", "foo:bar", "https://x/\x00"} {
		got, err := h.Render(notice{"ok", link})
		want := `href="#ZgotmplZ"`
		if link == "javascript&colon;foo" {
			want = `href="javascript&amp;colon;foo"`
		}
		if err != nil || !bytes.Contains(got, []byte(want)) {
			t.Errorf("%q: %s %v", link, got, err)
		}
	}
	m, err := jettmpl.CompileHTML[map[string]string](linkPage)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Render(map[string]string{"Name": "Only"}); err == nil || got != nil {
		t.Fatal("missing key")
	}
	r := m.Reply(map[string]string{"Name": `"Go"`, "URL": "/"})
	if r.Status != 200 || !bytes.Contains(r.Body, []byte(`title="&#34;Go&#34;"`)) {
		t.Fatal(r)
	}
}

func TestPathEscapes(t *testing.T) {
	const prefix, suffix = `<a href="`, `">go</a>`
	h, err := jettmpl.CompileHTML[notice](prefix + "{{.URL}}" + suffix)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"/a:b/%aF%20?x=+&y=2", "/a:b/%aF%20?x=&#43;&amp;y=2"},
		{"/%xx/%a/%", "/%25xx/%25a/%25"},
		{"/%%0A", "/%25%0A"},
		{"/Ж \"<", "/%d0%96%20%22%3c"},
		{"//example.test", "#ZgotmplZ"},
		{"/a\\b", "#ZgotmplZ"},
		{"/a\tb", "#ZgotmplZ"},
		{"/a\x7fb", "#ZgotmplZ"},
		{"/a\u00a0", "#ZgotmplZ"},
	} {
		want := prefix + tc.want + suffix
		dst := make([]byte, len(want))
		got, err := h.RenderInto(dst, notice{URL: tc.path})
		if err != nil || string(got) != want || &got[0] != &dst[0] {
			t.Errorf("path %q: got %q (%v), want %q in the supplied buffer", tc.path, got, err, want)
		}
	}
}

func FuzzHTMLContexts(f *testing.F) {
	h, err := jettmpl.CompileHTML[notice](linkPage)
	if err != nil {
		f.Fatal(err)
	}
	ref := template.Must(template.New("link").Parse(linkPage))
	for _, s := range []string{`" onmouseover="test`, "&<>+\"'", "Іздеу %20 + %FF #x", "Книга /?a=b&c=d", "%zz\x00", "a(b)%3d", "\xff", "</a><script>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 2048 {
			return
		}
		if !utf8.ValidString(s) {
			if out, err := h.Render(notice{s, "/"}); err == nil || out != nil {
				t.Fatal("invalid UTF-8 accepted")
			}
			return
		}
		// Compare only the common URL policy. Use the same unmodified input
		// in the quoted attributes and in the text node.
		link := strings.Map(func(c rune) rune {
			if c < 32 || c == 127 || c == '\\' {
				return '-'
			}
			return c
		}, s)
		data := notice{s, "https://example.test/" + link + "?a=1&b=two"}
		var want bytes.Buffer
		if err := ref.Execute(&want, data); err != nil {
			t.Fatal(err)
		}
		got, err := h.Render(data)
		if err != nil || !bytes.Equal(got, want.Bytes()) {
			t.Fatalf("got %q (%v), want %q", got, err, want.Bytes())
		}
	})
}

func TestHTMLRejectsUnsupportedSources(t *testing.T) {
	for _, src := range []string{
		`<script>{{.Name}}</script>`, `<a href={{.URL}}>go</a>`, `<a href='{{.URL}}'>go</a>`,
		`<a href="javascript:go()">go</a>`, `<a href="javascript&colon;go">go</a>`,
		`<a href="/{{.URL}}">go</a>`, `<a href="{{.URL}}{{.Name}}">go</a>`,
		`<p onclick="{{.Name}}">hi</p>`, `<p title="one" title="two">hi</p>`,
		`<p style="{{.Name}}">hi</p>`, `<p style="background:url(hi)">hi</p>`,
		`<p {{.Name}}="ok"></p>`, `<p title="a > b"></p>`, `<p title="{{.Name}}></p>`,
		`<svg></svg>`, `<!--{{.Name}}-->`, `<title><a></a></title>`, `{{template "content" .}}`,
		`{{.Missing}}`, `{{.Name | html}}`, `<p></b>`, `<p>`, `{{.Name`, `<p`, "\xff", "\x00",
		strings.Repeat("{{.Name}}", 65), strings.Repeat("x", 65537),
	} {
		if _, err := jettmpl.CompileHTML[notice](src); err == nil {
			t.Errorf("accepted %.90q", src)
		}
	}
	if _, err := jettmpl.CompileHTML[struct{ Name template.HTML }]("{{.Name}}"); err == nil {
		t.Fatal("trusted types accepted")
	}
	if _, err := jettmpl.CompileHTML[any]("{{.Name}}"); err == nil {
		t.Fatal("dynamic type accepted")
	}
}

func TestHTMLBoundedOutput(t *testing.T) {
	p, err := jettmpl.CompileHTML[notice](`<a href="{{.URL}}">{{.Name}}</a>`)
	if err != nil {
		t.Fatal(err)
	}
	dst := bytes.Repeat([]byte("x"), 65536)
	for _, v := range []notice{{strings.Repeat("&", 14000), "/"}, {"secret", strings.Repeat("(", 22000)}, {"secret", "\xff"}} {
		if out, err := p.RenderInto(dst, v); err == nil || out != nil || bytes.Count(dst, []byte("x")) != len(dst) {
			t.Fatal("partial write")
		}
		if got := p.Reply(v); got.Status != 500 || bytes.Contains(got.Body, []byte("secret")) {
			t.Fatal(got.Status)
		}
	}
	out, err := p.RenderInto(dst, notice{strings.Repeat("x", 65536-len(`<a href="/"></a>`)), "/"})
	if err != nil || len(out) != 65536 || &out[0] != &dst[0] {
		t.Fatal(err, len(out))
	}
	// The first escape stays intact, the incomplete one expands to %25.
	link := "/%2F%"
	name := strings.Repeat("x", len(dst)-len(`<a href="/%2F%25"></a>`))
	out, err = p.RenderInto(dst, notice{name, link})
	if err != nil || len(out) != len(dst) || &out[0] != &dst[0] {
		t.Fatal(err, len(out))
	}
	before := bytes.Clone(dst)
	if out, err := p.RenderInto(dst, notice{name + "x", link}); err == nil || out != nil || !bytes.Equal(dst, before) {
		t.Fatal("escaped URL exceeded the output limit or modified dst")
	}
	if out, err := new(jettmpl.HTML[notice]).Render(notice{}); err == nil || out != nil {
		t.Fatal("zero page")
	}
}

func TestLayoutBoundaries(t *testing.T) {
	const slot = `{{template "content" .}}`
	const part = `{{template "partials/item" .}}`
	for _, tc := range []struct{ layout, body, partial string }{
		{"empty", "", ""}, {slot + slot, "", ""}, {slot, slot, ""}, {slot, part, part},
		{slot, part, "</p>"}, {"<p>" + slot, "</p>", ""}, {slot, `{{template "partials/../key" .}}`, ""},
		{slot, part + part, strings.Repeat("x", 32768)}, {slot, part, strings.Repeat("x", 65537)},
		{slot, part + part, strings.Repeat("{{.URL}}", 33)},
		{slot, `{{template "partials/missing" .}}`, ""},
		{`<title>` + slot + `</title>`, "x", ""},
	} {
		files := fstest.MapFS{"partials/item.html": {Data: []byte(tc.partial)}}
		if _, err := jettmpl.CompileLayout[notice](tc.layout, tc.body, files); err == nil {
			t.Errorf("accepted %.60q, %.60q", tc.layout, tc.body)
		}
	}
}
