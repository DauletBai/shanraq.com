package main

import (
	"regexp"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestJetHTTPGuide(t *testing.T) {
	h := routes(t.Context(), new(web.Routes))
	for _, path := range []string{"/", "/go", "/docs", "/examples", "/cli", "/benchmarks"} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "#jethttp") || !strings.Contains(body, "JetHTTP") {
			t.Fatal(path, w.Code)
		}
		if path == "/docs" || path == "/examples" || path == "/cli" {
			if !strings.Contains(body, "go run ./examples/jethttp") {
				t.Errorf("missing JetHTTP launch command on %s", path)
			}
		}
		if path == "/go" && !strings.Contains(body, `href="/docs#jethttp">Try JetHTTP`) {
			t.Error("missing JetHTTP start link on Go page")
		}
		if strings.Contains(body, "JetHTTP preview") || path == "/docs" && (!strings.Contains(body, "--template api")) {
			t.Errorf("outdated JetHTTP guide on %s", path)
		}
		if path == "/benchmarks" {
			for _, want := range []string{`id="jethttp"`, "Full data and method", "387,041", "381,134", "60,108", "60,551", "Fiber 3.7.0", "Gorilla Mux", "Laravel Go", "Goravel (Gin)", "jethttp-20261222", "GET p99 ms"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
		}
	}
}

func TestProductionExamples(t *testing.T) {
	h := siteHandler(t.Context(), new(web.Routes), true)
	spans := regexp.MustCompile(`</?span[^>]*>`)
	for path, markers := range map[string][]string{
		"/go":               {"web.Routes", "GET /hello/{name}", "web.JSON", "jettmpl.CompileHTML", "/docs#websocket"},
		"/examples":         {"GET /hello/{name}", "web.DirectHTML", "/docs#websocket"},
		"/docs":             {"jethttp/web", "jethttp/ws", "go run ./examples/websocket", "view.ParseNative"},
		"/hello/Go":         {"Hello, Go!"},
		"/api/menu":         {"Milk tea", "65000"},
		"/examples/catalog": {"Milk tea", "Tea menu"},
	} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", path, nil))
		text := spans.ReplaceAllString(w.Body.String(), "")
		for _, marker := range markers {
			if w.Code != 200 || !strings.Contains(text, marker) {
				t.Errorf("%s: HTTP %d, missing %q", path, w.Code, marker)
			}
		}
	}
}
