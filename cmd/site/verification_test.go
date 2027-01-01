package main

import (
	"strings"
	"testing"
	"testing/fstest"

	"shanraq.com/jethttp/web"
)

func TestVerificationRoutes(t *testing.T) {
	const bing = "0123456789ABCDEF0123456789ABCDEF"
	const yandex = "0123456789abcdef"
	const key = yandex + yandex
	files := fstest.MapFS{
		"bing":     {Data: []byte(bing + "\n")},
		"yandex":   {Data: []byte(yandex)},
		"indexnow": {Data: []byte(key)},
		"other":    {Data: []byte("private")},
	}
	mux := new(web.Routes)
	if err := registerVerification(mux, files); err != nil {
		t.Fatal(err)
	}
	registerDiscovery(mux, []string{"/blood"})
	get := mux.Compile()
	for _, tc := range []struct{ path, kind, want string }{
		{"/BingSiteAuth.xml", "application/xml", "<user>" + bing + "</user>"},
		{"/yandex_" + yandex + ".html", "text/html", "Verification: " + yandex},
		{"/" + key + ".txt", "text/plain", key},
	} {
		w := web.NewResponse("test")
		get(w, testRequest("GET", tc.path, nil))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.kind) ||
			w.Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(w.Body.String(), tc.want) ||
			(tc.kind == "text/plain" && w.Body.String() != key) {
			t.Errorf("invalid %s proof", tc.kind)
		}
	}
	for _, path := range []string{"/other", "/search-verification/bing", "/yandex_0000000000000000.html", "/sitemap.xml"} {
		w := web.NewResponse("test")
		get(w, testRequest("GET", path, nil))
		if path == "/sitemap.xml" {
			if w.Code != 200 || strings.Count(w.Body.String(), "<loc>") != 1 || !strings.Contains(w.Body.String(), "/blood</loc>") {
				t.Error("unexpected verification URLs in sitemap")
			}
		} else if w.Code != 404 {
			t.Errorf("unexpected route %s", path)
		}
	}
	empty := new(web.Routes)
	if err := registerVerification(empty, fstest.MapFS{}); err != nil || len(empty.Patterns()) != 0 {
		t.Fatal("proofs must be optional")
	}
	for name := range files {
		if name == "other" {
			continue
		}
		files := fstest.MapFS{name: {Data: []byte("invalid/path")}}
		if err := registerVerification(new(web.Routes), files); err == nil || strings.Contains(err.Error(), "invalid/path") {
			t.Errorf("invalid %s proof not safely rejected", name)
		}
	}
}
