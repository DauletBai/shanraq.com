package scaffold

import (
	"os"
	"strings"
	"testing"
)

func TestHTML(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("views/native", 0700); err != nil {
		t.Fatal(err)
	}
	const source = "views/native/book.html"
	const dest = "book_html_gen.go"
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(source, "<p>{{.Name}} {{.Name}}</p>")
	if err := HTML("book"); err != nil {
		t.Fatal(err)
	}
	if err := HTML("book"); err != nil {
		t.Fatal(err)
	}
	write(source, "<p>{{.Title}}</p>")
	if err := HTML("book"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dest)
	if err != nil || !strings.Contains(string(b), "Title string") || strings.Contains(string(b), "p.Name") {
		t.Fatal(string(b), err)
	}
	for _, s := range []string{"{{.Reply}}", "{{.Live}}", "{{.LiveInto}}", "{{.ReplyInto}}", "<p onclick='{{.X}}'>"} {
		write(source, s)
		if HTML("book") == nil {
			t.Fatalf("accepted %s", s)
		}
	}
	write(source, "{{.X}}")
	write(dest, "package main")
	if HTML("book") == nil {
		t.Fatal("replaced custom code")
	}
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink("book.html", "views/native/copy.html"); err != nil {
			t.Skip(err)
		}
		if HTML("copy") == nil {
			t.Fatal("accepted symlink")
		}
	})
	for _, name := range []string{"../book", "a-b", "Book", "1", ""} {
		if HTML(name) == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

func TestHTMLComponents(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("views/native", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, src string) {
		if err := os.WriteFile("views/native/"+name+".html", []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("layout", `<main>{{template "content" .}}</main>`)
	write("row", `<p>{{.Name}}{{if .Sale}}Sale{{else}}Regular{{end}}</p>`)
	write("shop", `{{define "content"}}{{range .Items}}{{template "row" .}}{{end}}{{end}}{{template "layout" .}}`)
	if err := HTML("shop"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile("shop_html_gen.go")
	if err != nil || !strings.Contains(string(before), "Items []ShopPageItemsItem") {
		t.Fatal(err, string(before))
	}
	write("row", `<h2>{{.Name}}</h2><p>{{.Name}}</p>`)
	if err = HTML("shop"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile("shop_html_gen.go")
	if err != nil || string(before) == string(after) || !strings.Contains(string(after), "<h2>") {
		t.Fatal("stale component", err)
	}
	if strings.Count(string(after), `jettmpl.MustBinding("Name")`) != 1 ||
		strings.Count(string(after), "b.BoundText(shopBindingName, p.Name)") != 2 {
		t.Fatal("expected a single shared binding for the repeated name", string(after))
	}
	write("cycle", `{{template "cycle" .}}`)
	for _, src := range []string{
		`{{template "../outside" .}}`, `{{template "cycle" .}}`, `{{template "missing" .}}`,
		`{{template "row" .Record}}`, `{{if .Ok}}<p>{{else}}</p>{{end}}`,
		`{{if .Ok}}{{.Ok}}{{end}}`, `{{if .Ok}}<script></script>{{end}}`,
		`{{range .Rows}}{{range .Nested}}{{.Name}}{{end}}{{end}}`,
		`{{range .Rows}}<p>{{.X}}</p>{{else}}none{{end}}`,
		`{{range .Rows}}{{.Name}}{{end}}{{range .Rows}}{{.Price}}{{end}}`,
		`{{range $i,$v:=.Rows}}{{$v}}{{end}}`, `{{if .X | not}}yes{{end}}`,
		`{{.URL.Name}}`, `{{.Title | html}}`, `{{if .Ok}}{{.Live}}{{end}}`, `{{if .ReplyInto}}yes{{end}}`,
		`{{if .Ok}}` + strings.Repeat("{{.A}}", 64) + `{{end}}`,
	} {
		write("shop", src)
		if HTML("shop") == nil {
			t.Errorf("unexpected success for %q", src)
		}
	}
	previous, err := os.ReadFile("shop_html_gen.go")
	if err != nil || string(after) != string(previous) {
		t.Fatal("failed generation replaced previous file")
	}
}
