package view_test

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"shanraq.com/view"
)

func TestStaticHeaderOwnership(t *testing.T) {
	page := template.Must(template.New("page").Parse("test"))
	h := view.StaticHTML(page, "page", nil)
	get := func(encoding string) http.Header {
		w := httptest.NewRecorder()
		if encoding != "" {
			w.Header().Set("Content-Encoding", encoding)
		}
		h(w, httptest.NewRequest("GET", "/", nil))
		return w.Header()
	}
	first := get("")
	tag := first.Get("ETag")
	if tag == "" || first.Get("Content-Length") != "4" || first.Get("Accept-Ranges") != "bytes" {
		t.Fatal(first)
	}
	for key, values := range first {
		if len(values) != 1 || cap(values) != 1 {
			t.Fatalf("%s shares spare capacity", key)
		}
		values[0] = "modified"
		first.Add(key, "another")
	}
	second := get("gzip")
	if second.Get("Content-Length") != "" || second.Get("ETag") != tag ||
		second.Get("Content-Type") != "text/html; charset=utf-8" || second.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(second)
	}
}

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

func TestStaticConditionalPrecedence(t *testing.T) {
	h := view.StaticHTML(template.Must(template.New("page").Parse("page")), "page", nil)
	first := httptest.NewRecorder()
	h(first, httptest.NewRequest("GET", "/", nil))
	tag := first.Header().Get("ETag")
	for _, method := range []string{"GET", "HEAD"} {
		r := httptest.NewRequest(method, "/", nil)
		r.Header.Set("If-None-Match", tag)
		r.Header.Set("Range", "bytes=0-1")
		w := httptest.NewRecorder()
		for _, key := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Last-Modified"} {
			w.Header().Set(key, "old")
		}
		w.Header().Set("Vary", "Accept-Encoding")
		h(w, r)
		headers := w.Result().Header
		if w.Code != 304 || w.Body.Len() != 0 || headers.Get("ETag") != tag ||
			headers.Get("Vary") != "Accept-Encoding" || headers.Get("X-Content-Type-Options") != "nosniff" || len(headers) != 3 {
			t.Fatalf("%s: %d %v", method, w.Code, headers)
		}
		r.Header.Set("If-Match", `"stale"`)
		w = httptest.NewRecorder()
		h(w, r)
		if w.Code != 412 {
			t.Errorf("%s: ignored If-Match, got %d", method, w.Code)
		}
	}
}
