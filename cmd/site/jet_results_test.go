package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
)

func TestJetHTTPExperiment(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	for _, path := range []string{"/go", "/docs", "/benchmarks"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "#jethttp") || !strings.Contains(body, "JetHTTP IV") {
			t.Fatal(path, w.Code)
		}
		if path == "/benchmarks" {
			for _, want := range []string{`id="jethttp"`, "302,002", "275,615", "Gorilla Mux", "Laravel Go", "Goravel (Gin)", "Internal experiment", "IV p99.9 ms"} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
		}
	}
}
