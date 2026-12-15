package view

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
)

func TestBrowserDispatch(t *testing.T) {
	mux := new(shanraq.Mux)
	calls := 0
	hit := func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path == "/own" {
			w.WriteHeader(404)
		}
		_, _ = w.Write([]byte(r.Pattern + ":" + r.PathValue("id")))
	}
	for _, pattern := range []string{"GET /{$}", "GET /about", "GET /own", "GET /a/b", "GET /items/{id}", "GET /dir/{$}", "GET special.example/about", "HEAD /about", "POST /only"} {
		mux.HandleFunc(pattern, hit)
	}
	h := WithNotFound(mux, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("custom missing")) }))
	// Let the current Go toolchain define the redirect status.
	direct, wrapped := httptest.NewRecorder(), httptest.NewRecorder()
	for _, v := range []struct {
		h http.Handler
		w *httptest.ResponseRecorder
	}{{mux, direct}, {h, wrapped}} {
		r := httptest.NewRequest("GET", "/dir?q=1", nil)
		r.Header.Set("Accept", "text/html")
		v.h.ServeHTTP(v.w, r)
	}
	if wrapped.Code != direct.Code || wrapped.Header().Get("Location") != "/dir/?q=1" || wrapped.Header().Get("Location") != direct.Header().Get("Location") {
		t.Fatal(wrapped.Code, wrapped.Header())
	}
	for _, tc := range []struct {
		method, path, accept string
		status               int
		body                 string
	}{
		{"GET", "/", "text/html", 200, "GET /{$}:"},
		{"GET", "/about?ref=1", "text/html", 200, "GET /about:"},
		{"GET", "https://special.example/about", "text/html", 200, "GET special.example/about:"},
		{"HEAD", "/about", "text/html", 200, "HEAD /about:"},
		{"HEAD", "/dir/", "text/html", 200, "GET /dir/{$}:"},

		{"GET", "/items/a%2Fb", "text/html", 200, "GET /items/{id}:a/b"},
		{"GET", "/a%2Fb", "text/html", 404, "custom missing"},
		{"GET", "/own", "text/html", 404, "GET /own:"},
		{"GET", "/missing", "text/html", 404, "custom missing"},
		{"GET", "/missing", "application/json", 404, "404 page not found"},
		{"GET", "/api/missing", "text/html", 404, "404 page not found"},
		{"GET", "/only", "text/html", 405, "Method Not Allowed"},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.accept, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set("Accept", tc.accept)
			w := httptest.NewRecorder()
			calls = 0
			h.ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) || calls > 1 {
				t.Fatalf("%d %q, calls %d", w.Code, w.Body.String(), calls)
			}
			if tc.status == 405 && w.Header().Get("Allow") != "POST" {
				t.Fatal(w.Header())
			}
		})
	}
}
