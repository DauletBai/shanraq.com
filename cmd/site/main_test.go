package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestBrowserNotFound(t *testing.T) {
	mux := new(web.Routes)
	mux.Handle("POST /write", func(w *web.Response, r *web.Request) {})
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
		req := testRequest("GET", tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		w := web.NewResponse("test")
		h(w, req)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "<footer") != tc.html || tc.status == 405 && w.Header().Get("Allow") != "POST" {
			t.Errorf("%s: got %d %v", tc.path, w.Code, w.Header())
		}
	}
}

func TestWebsite(t *testing.T) {
	h := routes(t.Context(), new(web.Routes))
	for path, want := range map[string]string{
		"/healthz": `"status":"ok"`, "/readyz": `"status":"ok"`,
		"/": "Go, Rust and Blood frameworks", "/go": "A web framework", "/rust": "Inside the core", "/blood": "Interactive graphics", "/examples/settlement": "Real-time gross settlement", "/docs": "Getting started", "/cli": "CLI reference", "/examples": "Examples and demos",

		"/examples/catalog": "Tea menu", "/api/menu": "Milk tea", "/hello/Go": "Hello, Go!",
		"/assets/theme.css": "#2e2e2e", "/assets/theme.js": "localStorage", "/static/site.js": "querySelector",
		"/assets/brand/shanraq-light.svg": "#ffffff80", "/assets/pulse-line.svg": "comet-tail",
		"/static/waves-still.svg": "linearGradient",
		"/static/waves.svg":       "repeatCount=\"indefinite\"", "/assets/brand/shanraq.svg": "heartbeat",
		"/menu.css": "footer",
	} {
		t.Run(path, func(t *testing.T) {
			w := web.NewResponse("test")
			h(w, testRequest("GET", path, nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Fatalf("%s: %d, missing %q", path, w.Code, want)
			}
			if w.Header().Get("X-Request-ID") == "" {
				t.Error("missing request ID")
			}
			switch path {
			case "/go", "/docs", "/cli", "/examples":
				if strings.Count(w.Body.String(), `href="https://pkg.go.dev/shanraq.com@`+goVersion+`#section-readme"`) != 1 {
					t.Error("expected one direct link to the Go package README")
				}
			}
			if path == "/" || path == "/go" || path == "/rust" || path == "/blood" {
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
	h := routes(t.Context(), new(web.Routes))
	for _, path := range []string{"/static/", "/assets/", "/assets/brand/", "/assets/toggle.html", "/templates/layout.html"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 404 || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
}

func TestTeaPreview(t *testing.T) {
	h := routes(t.Context(), new(web.Routes))
	for _, path := range []string{"/examples/shop", "/examples/shop/products/1", "/examples/shop/products/1-morning-assam", "/examples/shop/products/2", "/examples/shop/products/3", "/examples/shop/products/4", "/examples/shop/products/5", "/examples/shop/products/6", "/examples/shop/shop.css", "/examples/shop/shop.js", "/examples/shop/experience.js", "/examples/shop/cart.js", "/examples/shop/dashboard.js", "/examples/shop/operations.js", "/examples/shop/owner.txt", "/examples/shop/privacy.txt", "/examples/shop/terms.txt", "/static/tea-preview.js"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Fatal(path, w.Code)
		}
		if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			for _, marker := range []string{`src="/examples/shop/experience.js`, `id="cart-status"`, `id="clear-cart"`, `src="/examples/shop/cart.js`, `id="favorites"`, `id="gallery"`, `id="rating-form"`, `id="delivery-address"`, `id="address-template"`, `id="store-template"`, `id="catalog-template"`, `id="checkout-template"`, `id="pay-method"`, `id="policies"`, `src="/examples/shop/dashboard.js`} {
				if !strings.Contains(w.Body.String(), marker) {
					t.Errorf("%s missing %s", path, marker)
				}
			}
			if w.Header().Get("X-Robots-Tag") != "noindex" || strings.Contains(w.Body.String(), "account.js") || strings.Contains(w.Body.String(), "password") || !strings.Contains(w.Body.String(), "/static/tea-preview.js") {
				t.Fatal("unexpected preview markup", path)
			}
		}
	}
	for _, tea := range []string{"assam", "jasmine", "rooibos"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", "/examples/shop/"+tea+".webp", nil))
		data := w.Body.Bytes()
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || len(data) < 12 ||
			string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			t.Errorf("invalid gallery image for %s", tea)
		}
	}
	for _, path := range []string{"/examples/shop/account.js", "/examples/shop/api/account/cart", "/examples/shop/api/account/profile", "/examples/shop/api/account/orders", "/examples/shop/api/admin/inventory", "/examples/shop/api/admin/sales", "/examples/shop/api/admin/payments", "/examples/shop/api/admin/refunds", "/examples/shop/api/admin/documents", "/examples/shop/api/admin/storefront", "/examples/shop/api/admin/checkout", "/examples/shop/api/admin/customers", "/examples/shop/api/checkout", "/examples/shop/_app/main.go", "/examples/shop/products/7", "/examples/shop/products/7-tea", "/examples/shop/products/1--tea", "/examples/shop/api/admin/catalog"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
}

func TestCLIInstallVersion(t *testing.T) {
	install := regexp.MustCompile(`go install shanraq\.com/cmd/shnrq@([[:alnum:].+-]+)`)
	for _, path := range []string{"../../README.md", "../../docs/cli.md", "../../docs/application.md", "../../docs/releases/" + goVersion + ".md"} {
		doc, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		matches := install.FindAllSubmatch(doc, -1)
		if len(matches) == 0 {
			t.Errorf("%s missing CLI installation", path)
		}
		for _, m := range matches {
			if string(m[1]) != goVersion {
				t.Errorf("%s installs %s, site uses %s", path, m[1], goVersion)
			}
		}
	}
}

func TestPublishedGoExamples(t *testing.T) {
	h := siteHandler(t.Context(), new(web.Routes), true)
	for _, path := range []string{"/", "/go", "/cli", "/docs", "/examples", "/llms.txt"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, goVersion) {
			t.Errorf("%s missing current release %s", path, goVersion)
		}
		if path == "/docs" && !strings.Contains(body, "/blob/"+goVersion+"/docs/releases/"+goVersion+".md#upgrading-from-rc8") {
			t.Error("missing RC8 migration guide")
		}
		if path == "/docs" && !strings.Contains(body, "/docs/releases/v0.1.0-rc.8.md#upgrading-from-rc7") {
			t.Error("missing RC7 template migration guide")
		}
		if (path == "/go" || path == "/cli") && !strings.Contains(body, "go install shanraq.com/cmd/shnrq@"+goVersion) {
			t.Errorf("%s missing pinned CLI installation", path)
		}
		if path == "/cli" {
			for _, want := range []string{`id="resource-admin"`, `id="order-desk"`, "bash examples/orders/demo.sh", "shnrq admin books --postgres", "https://pkg.go.dev/shanraq.com@" + goVersion + "/resource/admin", "/blob/" + goVersion + "/docs/application.md"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing admin guide entry %s", want)
				}
			}
		}
		if path == "/docs" {
			for _, pkg := range []string{"jethttp", "jethttp/web", "jettmpl", "jethttp/ws", "resource", "validation"} {
				if !strings.Contains(body, `href="https://pkg.go.dev/shanraq.com@`+goVersion+"/"+pkg+`"`) {
					t.Errorf("missing package reference for %s", pkg)
				}
			}
		}
		if path == "/go" || path == "/examples" {
			code := regexp.MustCompile(`</?span[^>]*>`).ReplaceAllString(body, "")
			for _, api := range []string{"web.Routes", "web.JSON", "jettmpl.CompileHTML"} {
				if !strings.Contains(code, api) {
					t.Errorf("%s missing %s in code samples", path, api)
				}
			}
		}
	}
}
