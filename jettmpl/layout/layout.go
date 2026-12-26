// Package layout renders trusted Jet Templates with shared layouts and helpers.
// Parse and register helpers before concurrent use. Dynamic values are text,
// quoted attributes, complete safe links or JSON in a fixed JSON-LD script.
// Never promote user input to HTML or let users supply template source.
package layout

import (
	"fmt"
	"io"
	"io/fs"
	"strings"

	"shanraq.com/jettmpl/source"
)

type HTML string
type FuncMap = source.FuncMap
type Template struct{ t *source.Template }

func New(name string) *Template { return &Template{source.New(name)} }

func Must(t *Template, err error) *Template {
	if err != nil {
		panic(err)
	}
	return t
}

func (t *Template) New(name string) *Template { return &Template{t.t.New(name)} }

func (t *Template) Clone() (*Template, error) { s, e := t.t.Clone(); return &Template{s}, e }

func (t *Template) Lookup(name string) *Template {
	s := t.t.Lookup(name)
	if s == nil {
		return nil
	}
	return &Template{s}
}

func (t *Template) Funcs(f FuncMap) *Template { t.t.Funcs(f); return t }

func (t *Template) Parse(s string) (*Template, error) { _, err := t.t.Parse(s); return t, err }

func ParseFS(f fs.FS, patterns ...string) (*Template, error) {
	s, e := source.ParseFS(f, patterns...)
	return &Template{s}, e
}

func (t *Template) ParseFS(f fs.FS, patterns ...string) (*Template, error) {
	_, e := t.t.ParseFS(f, patterns...)
	return t, e
}

func (t *Template) Execute(w io.Writer, data any) error {
	return t.ExecuteTemplate(w, t.t.Name(), data)
}

func (t *Template) ExecuteTemplate(w io.Writer, name string, data any) error {
	// Expand control flow before determining context. Only literals can affect
	// markup. Interpolations stay out of band until the complete tag is known.
	var doc strings.Builder
	var values []any
	err := t.t.Walk(name, data, func(s string) error { doc.WriteString(s); return nil }, func(v any) error {
		values = append(values, v)
		return doc.WriteByte(0)
	})
	if err != nil {
		return err
	}
	if len(values) == 0 {
		_, err = io.WriteString(w, doc.String())
		return err
	}
	r := renderer{values: values}
	if err = r.render(doc.String()); err != nil {
		return fmt.Errorf("jettmpl: %s: %w", name, err)
	}
	_, err = io.WriteString(w, r.out.String())
	return err
}
