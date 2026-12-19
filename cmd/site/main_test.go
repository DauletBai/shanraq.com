package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/config"
)

func TestBrowserNotFound(t *testing.T) {
	mux := new(shanraq.Mux)
	mux.HandleFunc("POST /write", func(w http.ResponseWriter, r *http.Request) {})
	h := routes(t.Context(), mux)
	for _, tc := range []struct {
		path, accept string
		status       int
		html         bool
	}{
		{"/missing", "text/html,application/xhtml+xml", 404, true},
		{"/missing", "application/json", 404, false},
		{"/api/missing", "text/html", 404, false},
		{"/write", "text/html", 405, false},
		{"/hello/Pat", "text/html", 200, false},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "<footer") != tc.html || tc.status == 405 && w.Header().Get("Allow") != "POST" {
			t.Errorf("%s: got %d %v", tc.path, w.Code, w.Header())
		}
	}
}

func TestWebsite(t *testing.T) {
	h := shanraq.Handler(config.HTTP{}, routes(t.Context(), new(shanraq.Mux)))
	for path, want := range map[string]string{
		"/healthz": `"status":"ok"`, "/readyz": `"status":"ok"`,
		"/": "Go and Rust frameworks", "/go": "A web framework", "/rust": "Inside the core", "/examples/settlement": "Real-time gross settlement", "/docs": "Getting started", "/cli": "CLI reference", "/examples": "Live examples",
		"/examples/realtime": "Real-time orders", "/live/client.js": "export function connect",
		"/examples/catalog": "Tea menu", "/api/menu": "Milk tea", "/hello/Go": "Hello, Go!",
		"/assets/theme.css": "#2e2e2e", "/assets/theme.js": "localStorage", "/static/site.js": "querySelector",
		"/assets/brand/shanraq-light.svg": "#ffffff80", "/assets/pulse-line.svg": "comet-tail",
		"/static/waves.svg": "linearGradient", "/assets/brand/shanraq.svg": "heartbeat",
		"/menu.css": "footer",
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
			switch path {
			case "/go", "/docs", "/cli", "/examples":
				if strings.Count(w.Body.String(), `href="https://pkg.go.dev/shanraq.com#section-readme"`) != 1 {
					t.Error("expected one direct link to the Go package README")
				}
			}
			if path == "/" || path == "/go" || path == "/rust" {
				beforeTitle, _, found := strings.Cut(w.Body.String(), "<h1>")
				if !found || !strings.Contains(beforeTitle, `<picture class="brand-pulse"`) ||
					!strings.Contains(beforeTitle, `src="/assets/brand/readme-pulse.svg"`) ||
					!strings.Contains(beforeTitle, `media="(prefers-reduced-motion: reduce)" srcset="/assets/brand/readme-pulse-still.svg"`) {
					t.Fatal("missing heartbeat above the homepage title")
				}
			}
			if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
				csp := w.Header().Get("Content-Security-Policy")
				if !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-inline") ||
					strings.Contains(w.Body.String(), "<style>") || strings.Contains(w.Body.String(), "<script>") {
					t.Errorf("unexpected HTML policy or inline code on %s", path)
				}
				for _, s := range []string{"/assets/brand/shanraq-light.svg", "data-toggle-theme", "/assets/theme.js", "/assets/theme.css"} {
					if !strings.Contains(w.Body.String(), s) {
						t.Errorf("%s missing %q", path, s)
					}
				}
			}
		})
	}
}

func TestPrivateFiles(t *testing.T) {
	h := shanraq.Handler(config.HTTP{}, routes(t.Context(), new(shanraq.Mux)))
	for _, path := range []string{"/static/", "/assets/", "/assets/brand/", "/assets/toggle.html", "/templates/layout.html"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
}

func TestTeaPreview(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	for _, path := range []string{"/examples/shop", "/examples/shop/products/1", "/examples/shop/products/2", "/examples/shop/products/3", "/examples/shop/products/4", "/examples/shop/products/5", "/examples/shop/products/6", "/examples/shop/shop.css", "/examples/shop/shop.js", "/examples/shop/operations.js", "/static/tea-preview.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Fatal(path, w.Code)
		}
		if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			if w.Header().Get("X-Robots-Tag") != "noindex" || strings.Contains(w.Body.String(), "account.js") || strings.Contains(w.Body.String(), "password") || !strings.Contains(w.Body.String(), "/static/tea-preview.js") {
				t.Fatal("unexpected preview markup", path)
			}
		}
	}
	for _, path := range []string{"/examples/shop/account.js", "/examples/shop/api/admin/inventory", "/examples/shop/api/admin/sales", "/examples/shop/_app/main.go", "/examples/shop/products/7"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
}
