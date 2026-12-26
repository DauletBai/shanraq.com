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

type product struct {
	Name, URL string
	Stock     bool
}
type catalog struct {
	Open     bool
	Empty    string
	Featured product
	Items    []product
	Groups   []catalog
}

const rows = `{{range .Items}}{{if .Stock}}<a href="{{.URL}}">{{.Name}}</a>{{else}}<i>{{.Name}}</i>{{end}}{{else}}<b>{{.Empty}}</b>{{end}}`
const section = `<section>{{if .Open}}` + rows + `{{else}}Closed{{end}}</section>`

func FuzzHTMLBlocks(f *testing.F) {
	page, err := jettmpl.CompileHTML[catalog](section)
	if err != nil {
		f.Fatal(err)
	}
	ref := template.Must(template.New("test").Parse(section))
	f.Add("Шай & tea", true, true)
	f.Add("<b>foo</b>", true, false)
	f.Add("</i>", false, false)
	f.Fuzz(func(t *testing.T, name string, open, empty bool) {
		if len(name) > 1024 {
			return
		}
		data := catalog{Open: open, Empty: name}
		if !empty {
			data.Items = []product{{name, "/tea?x=1&y=2", true}, {name, "/", false}, {name, "javascript:bad", true}}
		}
		out, err := page.Render(data)
		if open && !utf8.ValidString(name) {
			if err == nil || out != nil {
				t.Fatal("invalid encoding")
			}
			return
		}
		var want bytes.Buffer
		if e := ref.Execute(&want, data); e != nil || err != nil || !bytes.Equal(want.Bytes(), out) {
			t.Fatalf("got %q (%v), want %q (%v)", out, err, want.String(), e)
		}
	})
}

func TestScopedComponents(t *testing.T) {
	files := fstest.MapFS{"partials/card.html": {Data: []byte(`<p>{{if .Stock}}<a href="{{.URL}}">{{.Name}}</a>{{else}}{{.Name}}{{end}}</p>`)}}
	const layout = `<main>{{template "partials/card" .Featured}}{{template "content" .}}<i>{{.Empty}}</i></main>`
	const content = `{{range .Groups}}{{range .Items}}{{template "partials/card" .}}{{else}}{{.Empty}}{{end}}{{end}}`
	page, err := jettmpl.CompileLayout[catalog](layout, content, files)
	if err != nil {
		t.Fatal(err)
	}
	clear(files)
	data := catalog{Featured: product{"Tea & coffee", "/buy", true}, Empty: "End", Groups: []catalog{
		{Items: []product{{"<tea>", "javascript:bad", true}, {"Sold", "\xff", false}}},
		{Empty: "Empty"},
	}}
	want := `<main><p><a href="/buy">Tea &amp; coffee</a></p><p><a href="#ZgotmplZ">&lt;tea&gt;</a></p><p>Sold</p>Empty<i>End</i></main>`
	for i := range 8 {
		t.Run(strings.Repeat("a", i+1), func(t *testing.T) {
			t.Parallel()
			dst := make([]byte, len(want))
			got, err := page.RenderInto(dst, data)
			if err != nil || string(got) != want || &got[0] != &dst[0] {
				t.Fatalf("%s %v", got, err)
			}
			clear(got)
		})
	}
}

func TestBlocksRejectInvalidScopes(t *testing.T) {
	for _, src := range []string{
		"{{if .Empty}}a{{end}}", "{{range .Open}}{{end}}", "{{if .Open}}", "{{else}}", "{{end}}",
		"{{if .Open}}{{else}}{{else}}{{end}}", "{{range .Items}}{{.Empty}}{{end}}",
		"{{range .Items}}{{else}}{{.Name}}{{end}}", "{{if .Open}}{{else}}{{.Bad}}{{end}}",
		"{{if .Open}}<p>{{else}}</p>{{end}}", "<p>{{if .Open}}</p>{{end}}",
		"{{range .Items}}{{if .Stock}}</li>{{end}}{{end}}",
		`<a href="{{if .Open}}">x</a>`, `<title>{{if .Open}}test{{end}}</title>`,
		strings.Repeat("{{if .Open}}", 17) + strings.Repeat("{{end}}", 17),
		strings.Repeat("{{.Empty}}", 63) + "{{if .Open}}{{.Empty}}{{end}}",
	} {
		if _, err := jettmpl.CompileHTML[catalog](src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	if _, err := jettmpl.CompileHTML[map[string]string]("{{if .Flag}}{{end}}"); err == nil {
		t.Error("untyped condition")
	}
	const slot = `{{template "content" .}}`
	for _, src := range []string{`{{template "partials/card" .Empty}}`, `{{template "partials/card" .}}`, `{{template "partials/card" .Featured.Name}}`, slot} {
		if _, err := jettmpl.CompileLayout[catalog]("{{if .Open}}"+src+"{{end}}"+slot, "", fstest.MapFS{"partials/card.html": {Data: []byte("{{.Name}}")}}); err == nil {
			t.Error(src)
		}
	}
}

func TestBlockLimits(t *testing.T) {
	page, err := jettmpl.CompileHTML[catalog](`{{range .Groups}}{{range .Items}}{{.Name}}{{end}}{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	data := catalog{Groups: []catalog{{Items: make([]product, 510)}, {}}}
	buf := bytes.Repeat([]byte("x"), 65536)
	fail := func() {
		t.Helper()
		if got, err := page.RenderInto(buf, data); err == nil || got != nil || bytes.Count(buf, []byte("x")) != len(buf) {
			t.Fatal("expected failure with untouched buffer")
		}
	}
	if got, err := page.RenderInto(buf, data); err != nil || len(got) != 0 {
		t.Fatal(err)
	}
	data.Groups[1].Items = []product{{}}
	fail()
	data.Groups[1].Items = nil
	data.Groups[0].Items[0].Name = "secret"
	data.Groups[0].Items[509].Name = "\xff"
	fail()
	data.Groups[0].Items[509].Name = strings.Repeat("&", 13107)
	fail()
	data.Groups[0].Items[0].Name = "x"
	if got, err := page.RenderInto(buf, data); err != nil || len(got) != 65536 || &got[0] != &buf[0] {
		t.Fatal(err, len(got))
	}
}

func TestBlockReplay(t *testing.T) {
	// The same name needs distinct URL and text handling. Repeated text can
	// span different literals and quoted attributes in the same scope.
	const item = `{{if .Stock}}<a href="{{.Name}}" title="{{.Name}}">{{.Name}}:{{.Name}}</a>{{else}}<i>{{.Name}}{{.Name}}</i>{{end}}`
	const src = `{{range .Items}}` + item + `{{else}}{{.Empty}}{{end}}`
	page, err := jettmpl.CompileHTML[catalog](src)
	if err != nil {
		t.Fatal(err)
	}
	ref := template.Must(template.New("rows").Parse(src))
	for _, n := range []int{0, 1, 31, 32, 33, 127, 128, 129, 511, 512} {
		data := catalog{Items: make([]product, n), Empty: "empty & safe"}
		for i := range data.Items {
			name := []string{"javascript:alert(1)", "a&b", "", "/a%20b", "/x+y", "<x>"}[i%6]
			data.Items[i] = product{Name: name, Stock: i%4 != 1}
		}
		var want bytes.Buffer
		if err := ref.Execute(&want, data); err != nil {
			t.Fatal(err)
		}
		dst := make([]byte, want.Len())
		got, err := page.RenderInto(dst, data)
		if err != nil || !bytes.Equal(got, want.Bytes()) || &got[0] != &dst[0] {
			t.Fatalf("%d rows: got %d bytes, want %d (%v)", n, len(got), want.Len(), err)
		}
	}
}

func TestBlockReplayOverflow(t *testing.T) {
	// A nested list uses the smallest trace. Exercise each limit separately,
	// including a late validation error on both sides of the boundary.
	for _, body := range []string{
		`{{.Name}}{{.Name}}{{.URL}}`,
		`{{if .Stock}}a{{else}}b{{end}}{{if .Stock}}c{{end}}`,
	} {
		src := `{{if .Open}}{{range .Items}}` + body + `{{end}}{{.Empty}}{{end}}`
		page, err := jettmpl.CompileHTML[catalog](src)
		if err != nil {
			t.Fatal(err)
		}
		ref := template.Must(template.New("nested").Parse(src))
		for _, n := range []int{31, 32, 512} {
			data := catalog{Open: true, Items: make([]product, n), Empty: "end"}
			for i := range data.Items {
				data.Items[i] = product{"<&", "x", i%2 == 0}
			}
			var want bytes.Buffer
			if err := ref.Execute(&want, data); err != nil {
				t.Fatal(err)
			}
			dst := make([]byte, want.Len())
			got, err := page.RenderInto(dst, data)
			if err != nil || !bytes.Equal(got, want.Bytes()) {
				t.Fatalf("%d rows %s: %v", n, body, err)
			}
			data.Empty = "\xff"
			before := bytes.Repeat([]byte{0x5a}, len(dst))
			copy(dst, before)
			if got, err := page.RenderInto(dst, data); err == nil || got != nil || !bytes.Equal(dst, before) {
				t.Fatalf("%d rows: invalid suffix changed destination", n)
			}
		}
	}
}

func TestRepeatedTextLimit(t *testing.T) {
	page, err := jettmpl.CompileHTML[catalog](`{{if .Open}}{{.Empty}}{{.Empty}}{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	data := catalog{Open: true, Empty: strings.Repeat("&", 6553) + "abc"}
	dst := make([]byte, 65536)
	got, err := page.RenderInto(dst, data)
	if err != nil || len(got) != len(dst) || !bytes.Equal(got[:32768], got[32768:]) {
		t.Fatal("exact repeated output did not fit")
	}
	before := bytes.Clone(dst)
	data.Empty += "x"
	if got, err := page.RenderInto(dst, data); err == nil || got != nil || !bytes.Equal(before, dst) {
		t.Fatal("oversized repeated output changed destination")
	}
}
