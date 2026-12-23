package view_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	shnrq "shanraq.com"
	"shanraq.com/view"
)

type book struct{ Name, URL string }

func bookFiles() fstest.MapFS {
	return fstest.MapFS{
		"layouts/base.html":      {Data: []byte(`<!doctype html><html lang="kk"><head><title>{{.Name}}</title></head><body>{{template "partials/header" .}}<main>{{template "content" .}}</main></body></html>`)},
		"partials/header.html":   {Data: []byte(`<header>{{template "partials/nav" .}}</header>`)},
		"partials/nav.html":      {Data: []byte(`<a href="/">Home</a>`)},
		"pages/public/book.html": {Data: []byte(`<h1>{{.Name}}</h1><a href="{{.URL}}" title="{{.Name}}">Read</a>`)},
	}
}

func TestNativeHandler(t *testing.T) {
	files := bookFiles()
	for _, name := range []string{"../book", "./book", "missing", "public/../book"} {
		if _, err := view.ParseNative[book](files, "base", name); err == nil {
			t.Fatal(name)
		}
	}
	p, err := view.ParseNative[book](files, "base", "public/book")
	if err != nil {
		t.Fatal(err)
	}
	clear(files)
	handle := view.NativeHandler(p, func(_ context.Context, in shnrq.Input) (book, error) {
		if in.ID == "" {
			return book{}, errors.New("confidential")
		}
		return book{in.ID, "/go?q=1&x=2"}, nil
	})
	if r := handle(t.Context(), shnrq.Input{}); r.Status != 500 || bytes.Contains(r.Body, []byte("confidential")) {
		t.Fatal(r)
	}
	for i := range 16 {
		t.Run(strings.Repeat("x", i+1), func(t *testing.T) {
			t.Parallel()
			name := strings.Repeat("x", i+1)
			for range 2 {
				r := handle(t.Context(), shnrq.Input{ID: name + " & Go"})
				want := `<header><a href="/">Home</a></header><main><h1>` + name + ` &amp; Go</h1><a href="/go?q=1&amp;x=2" title="` + name + ` &amp; Go">Read</a></main>`
				if r.Status != 200 || !bytes.Contains(r.Body, []byte(want)) {
					t.Fatal(string(r.Body))
				}
				clear(r.Body)
			}
		})
	}
}

func BenchmarkBookLayout(b *testing.B) {
	files := bookFiles()
	p, err := view.ParseNative[book](files, "base", "public/book")
	if err != nil {
		b.Fatal(err)
	}
	standard, err := view.Parse(files, "base", nil)
	if err != nil {
		b.Fatal(err)
	}
	load := func(context.Context, shnrq.Input) (book, error) { return book{"Tea & coffee", "/go?q=1&x=2"}, nil }
	a, c := view.NativeHandler(p, load), view.Handler(standard, "public/book", load)
	got, want := a(b.Context(), shnrq.Input{}), c(b.Context(), shnrq.Input{})
	if got.Status != 200 || want.Status != 200 || !bytes.Equal(got.Body, want.Body) {
		b.Fatal(string(got.Body), string(want.Body))
	}
	b.Run("Standard", func(b *testing.B) { benchmarkRender(b, c) })
	b.Run("Native", func(b *testing.B) { benchmarkRender(b, a) })
}
