package view_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	shnrq "shanraq.com"
	"shanraq.com/view"
)

func benchmarkPages(b *testing.B) *view.Set {
	b.Helper()
	set, err := view.Parse(fstest.MapFS{
		"layouts/base.html": {Data: []byte(`<!doctype html><title>{{.}}</title><main>{{template "content" .}}</main>`)},
		"pages/home.html":   {Data: []byte(`<h1>{{.}}</h1>` + strings.Repeat("<p>Available worldwide</p>", 64) + `<a href="/search?q={{.}}">Search</a>`)},
	}, "base", nil)
	if err != nil {
		b.Fatal(err)
	}
	return set
}

func BenchmarkDynamic(b *testing.B) {
	set := benchmarkPages(b)
	action := view.Handler(set, "home", func(context.Context, shnrq.Input) (string, error) { return "Tea & coffee", nil })
	benchmarkRender(b, action)
}

func benchmarkRender(b *testing.B, action shnrq.Action) {
	b.Helper()
	ctx := context.Background()
	want := action(ctx, shnrq.Input{})
	if want.Status != 200 || !strings.Contains(string(want.Body), "Tea &amp; coffee") {
		b.Fatal(want.Status)
	}
	b.ReportAllocs()
	for b.Loop() {
		got := action(ctx, shnrq.Input{})
		if got.Status != 200 || len(got.Body) != len(want.Body) {
			b.Fatal(got.Status)
		}
	}
}

func BenchmarkPreRender(b *testing.B) {
	action, err := benchmarkPages(b).PreRender("home", "Tea & coffee")
	if err != nil {
		b.Fatal(err)
	}
	benchmarkRender(b, action)
}

func TestPagesIsolateAndEscape(t *testing.T) {
	set, err := view.Parse(fstest.MapFS{
		"layouts/base.html": {Data: []byte(`{{template "content" .}}`)},
		"pages/home.html":   {Data: []byte(`<a href="{{.}}">{{.}}</a>`)},
		"pages/bad.html":    {Data: []byte(`secret{{.Missing}}`)},
		"pages/large.html":  {Data: []byte(`{{.}}`)},
	}, "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	const data = "javascript:alert(1)<img>"
	frozen, err := set.PreRender("home", data)
	if err != nil {
		t.Fatal(err)
	}
	dynamic := view.Handler(set, "home", func(_ context.Context, in shnrq.Input) (string, error) { return in.ID, nil })
	for _, act := range []shnrq.Action{dynamic, frozen} {
		for range 2 {
			got := act(t.Context(), shnrq.Input{ID: data})
			if got.Status != 200 || string(got.Body) != `<a href="#ZgotmplZ">javascript:alert(1)&lt;img&gt;</a>` {
				t.Fatal(string(got.Body))
			}
			clear(got.Body)
		}
	}
	for _, name := range []string{"unknown", "bad", "large"} {
		if _, err := set.PreRender(name, strings.Repeat("a", 65537)); err == nil {
			t.Fatal(name)
		}
	}
	for i := range 16 {
		t.Run(strings.Repeat("x", i+1), func(t *testing.T) {
			t.Parallel()
			data := strings.Repeat("z", i*100)
			got := dynamic(t.Context(), shnrq.Input{ID: data})
			if string(got.Body) != `<a href="`+data+`">`+data+`</a>` {
				t.Fatal("incorrect response")
			}
		})
	}
}
