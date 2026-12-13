package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebsite(t *testing.T) {
	h := routes()
	for path, want := range map[string]string{
		"/healthz": `"status":"ok"`, "/readyz": `"status":"ok"`,
		"/": "A web framework", "/docs": "Getting started", "/cli": "CLI reference", "/examples": "Live examples",
		"/examples/catalog": "Tea menu", "/api/menu": "Milk tea", "/hello/Go": "Hello, Go!",
		"/assets/theme.css": "#2e2e2e", "/assets/theme.js": "localStorage", "/static/site.js": "querySelector",
		"/assets/brand/shanraq-light.svg": "#ffffff80", "/assets/pulse-line.svg": "comet-tail",
		"/static/waves.svg": "linearGradient", "/assets/brand/shanraq.svg": "heartbeat",
	} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Fatalf("%s: %d, missing %q", path, w.Code, want)
			}
			if w.Header().Get("X-Request-ID") == "" {
				t.Error("missing request ID")
			}
			if path == "/" {
				beforeTitle, _, found := strings.Cut(w.Body.String(), "<h1>")
				if !found || !strings.Contains(beforeTitle, `class="brand-pulse"`) {
					t.Fatal("missing heartbeat above the homepage title")
				}
			}
			if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
				for _, s := range []string{"/assets/brand/shanraq-light.svg", "data-toggle-theme", "/assets/theme.js", "/assets/theme.css"} {
					if !strings.Contains(w.Body.String(), s) {
						t.Errorf("%s missing %q", path, s)
					}
				}
			}
		})
	}
}
