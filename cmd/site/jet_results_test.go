package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
)

func TestJetHTTPPreview(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	for _, path := range []string{"/go", "/docs", "/benchmarks"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "#jethttp") || !strings.Contains(body, "JetHTTP") {
			t.Fatal(path, w.Code)
		}
		if path == "/benchmarks" {
			for _, want := range []string{`id="jethttp"`, "387,041", "381,134", "60,108", "60,551", "Shanraq ReadHTTP", "Fiber 3.7.0", "Gorilla Mux", "Laravel Go", "Goravel (Gin)", "jethttp-20261222", "GET p99 ms"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
		}
	}
}
