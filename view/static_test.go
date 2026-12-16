package view_test

import (
	"html/template"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"shanraq.com/view"
)

func TestStaticHTML(t *testing.T) {
	var calls atomic.Int32
	page := template.Must(template.New("item").Funcs(template.FuncMap{"count": func() string { calls.Add(1); return "item" }}).Parse("{{count}} {{.}}"))
	h := view.StaticHTML(page, "item", "<one>")
	const want = "item &lt;one&gt;"
	get := func(method, match string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/test", nil)
		if match != "" {
			req.Header.Set("If-None-Match", match)
		}
		h(w, req)
		return w
	}
	if get("POST", "").Code != 405 || calls.Load() != 0 {
		t.Fatal("unexpected render on POST")
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			w := get("GET", "")
			if w.Code != 200 || w.Body.String() != want {
				t.Error("incomplete response")
			}
		})
	}
	wg.Wait()
	etag := get("GET", "").Header().Get("ETag")
	if etag == "" || calls.Load() != 1 {
		t.Fatal("expected one render with a validator")
	}
	if w := get("HEAD", ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatal("bad HEAD")
	}
	if w := get("GET", "W/"+etag); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("bad conditional GET")
	}
	partial := httptest.NewRecorder()
	rangeRequest := httptest.NewRequest("GET", "/test", nil)
	rangeRequest.Header.Set("Range", "bytes=0-3")
	h(partial, rangeRequest)
	if partial.Code != 206 || partial.Body.String() != "item" {
		t.Fatal("bad range response")
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("If-None-Match", etag)
	view.StaticHTML(page, "item", "two")(w, r)
	if w.Code != 200 || w.Body.String() != "item two" {
		t.Fatal("stale representation")
	}
	w = httptest.NewRecorder()
	view.StaticHTML(page, "missing", nil)(w, r)
	if w.Code != 500 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("expected private error")
	}
}
