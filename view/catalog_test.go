package view_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"testing"
	"testing/fstest"

	shnrq "shanraq.com"
	"shanraq.com/internal/benchhtml"
	"shanraq.com/jettmpl"
	"shanraq.com/view"
)

type catalogItem struct {
	Name, URL string
	Available bool
}

type catalogData struct {
	Title    string
	Featured catalogItem
	Items    []catalogItem
}

func catalogFixture(t testing.TB, n int) (*jettmpl.HTML[catalogData], catalogData, shnrq.Action) {
	t.Helper()
	files := fstest.MapFS{
		"layouts/base.html":  {Data: []byte(`<main><h1>{{.Title}}</h1>{{template "content" .}}</main>`)},
		"pages/catalog.html": {Data: []byte(`{{template "partials/book" .Featured}}<section>{{range .Items}}{{template "partials/book" .}}{{else}}<p>No books yet</p>{{end}}</section>`)},
		"partials/book.html": {Data: []byte(`<article>{{if .Available}}<a href="{{.URL}}" title="{{.Name}}">{{.Name}}</a>{{else}}<span>{{.Name}}</span>{{end}}</article>`)},
	}
	native, err := view.ParseNative[catalogData](files, "base", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	standard, err := view.Parse(files, "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	data := catalogData{Title: "Tea & coffee", Featured: catalogItem{"Go <Basics>", "/go", true}}
	for i := range n {
		data.Items = append(data.Items, catalogItem{fmt.Sprintf("Шай & Tea %d", i), fmt.Sprintf("/books/%d?lang=kk&format=epub", i), i%3 != 0})
	}
	load := func(context.Context, shnrq.Input) (catalogData, error) { return data, nil }
	return native, data, view.Handler(standard, "catalog", load)
}

func catalogActions(t testing.TB, n int) (shnrq.Action, shnrq.Action) {
	t.Helper()
	page, data, c := catalogFixture(t, n)
	a := view.NativeHandler(page, func(context.Context, shnrq.Input) (catalogData, error) { return data, nil })
	got, want := a(t.Context(), shnrq.Input{}), c(t.Context(), shnrq.Input{})
	if got.Status != 200 || want.Status != 200 || !bytes.Equal(got.Body, want.Body) || bytes.Count(got.Body, []byte("<article>")) != n+1 {
		t.Fatalf("catalog size %d: got %d (%d bytes), want %d (%d bytes)", n, got.Status, len(got.Body), want.Status, len(want.Body))
	}
	return a, c
}

func TestCatalogActions(t *testing.T) {
	for _, n := range []int{0, 1, 24, 128, 480} {
		catalogActions(t, n)
	}
}

func BenchmarkCatalogLayout(b *testing.B) {
	for _, n := range []int{0, 24, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			native, standard := catalogActions(b, n)
			b.Run("Standard", func(b *testing.B) { benchmarkRender(b, standard) })
			b.Run("Native", func(b *testing.B) { benchmarkRender(b, native) })
		})
	}
}

// Include the real per-connection buffer, header encoding, transport and client.
// Each client verifies the entire response against the standard renderer.
func BenchmarkNativeCatalogTCP(b *testing.B) {
	for _, n := range []int{24, 128, 480} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			benchmarkCatalogTCP(b, n, 8)
		})
	}
}

func BenchmarkNativeCatalogBurstTCP(b *testing.B) {
	benchmarkCatalogTCP(b, 128, 64)
}

func benchmarkCatalogTCP(b *testing.B, rows, clients int) {
	handle, ref := catalogActions(b, rows)
	want := ref(b.Context(), shnrq.Input{})
	srv, err := shnrq.New(shnrq.Config{Host: "web.test", AllowAnonymous: true, BrowserReads: true, MaxRequests: 1000},
		[]shnrq.Endpoint{{Method: "GET", Path: "/", Handle: handle}})
	if err != nil {
		b.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	defer srv.Close()
	b.ReportAllocs()
	benchhtml.RunClients(b, ln, want.Body, clients)
}
