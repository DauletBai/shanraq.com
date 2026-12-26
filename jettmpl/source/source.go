// Package source executes trusted Jet Templates for Go generation and plain text.
// It uses Go's syntax parser only. Never use plain output as HTML.
package source

import (
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"strings"
	"text/template/parse"
)

type FuncMap map[string]any
type Template struct {
	name  string
	trees map[string]*parse.Tree
	funcs FuncMap
}

func New(name string) *Template { return &Template{name, make(map[string]*parse.Tree), make(FuncMap)} }

func (t *Template) New(name string) *Template { return &Template{name, t.trees, t.funcs} }

func (t *Template) Clone() (*Template, error) {
	return &Template{t.name, maps.Clone(t.trees), maps.Clone(t.funcs)}, nil
}

func (t *Template) Funcs(f FuncMap) *Template { maps.Copy(t.funcs, f); return t }

func (t *Template) Lookup(name string) *Template {
	if t.trees[name] == nil {
		return nil
	}
	return t.New(name)
}

func (t *Template) Parse(s string) (*Template, error) {
	if strings.ContainsRune(s, 0) {
		return nil, fmt.Errorf("jettmpl: invalid source")
	}
	trees, err := parse.Parse(t.name, s, "", "", t.funcs, builtins)
	if err != nil {
		return nil, err
	}
	for k, tree := range trees {
		if t.trees[k] == nil || !parse.IsEmptyTree(tree.Root) {
			t.trees[k] = tree
		}
	}
	return t, nil
}

func ParseFS(f fs.FS, patterns ...string) (*Template, error) {
	return (*Template)(nil).ParseFS(f, patterns...)
}

func (t *Template) ParseFS(f fs.FS, patterns ...string) (*Template, error) {
	if len(patterns) == 0 {
		return nil, fmt.Errorf("jettmpl: no patterns")
	}
	for _, pattern := range patterns {
		files, err := fs.Glob(f, pattern)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("jettmpl: no match for %s", pattern)
		}
		for _, file := range files {
			b, e := fs.ReadFile(f, file)
			if e != nil {
				return nil, e
			}
			name := path.Base(file)
			if t == nil {
				t = New(name)
			}
			if _, e = t.New(name).Parse(string(b)); e != nil {
				return nil, e
			}
		}
	}
	return t, nil
}

func (t *Template) Execute(w io.Writer, data any) error { return t.ExecuteTemplate(w, t.name, data) }

func (t *Template) ExecuteTemplate(w io.Writer, name string, data any) error {
	return t.Walk(name, data, func(s string) error { _, err := io.WriteString(w, s); return err }, func(v any) error { _, err := fmt.Fprint(w, v); return err })
}

func (t *Template) Name() string { return t.name }
