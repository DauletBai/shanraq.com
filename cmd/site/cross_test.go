package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRustBenchmarkSummary(t *testing.T) {
	h := benchmarkSite(t.Context())
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/rust/benchmarks")
	html := w.Body.String()
	if w.Code != 200 || strings.Count(html, "<meter ") != 12 || strings.Count(html, "<table>") != 2 {
		t.Fatal("expected only the two XLIII summary tables")
	}
	for _, want := range []string{"XLIII", "128 warm", "Battery power", "Low Power Mode off", "213,451", "18,455", "1,695,744", "248,832", "11 of 20", "Only aggregate results", "19 Dec 2026"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, path := range []string{"/rust", "/rust/docs", "/rust/cli", "/rust/benchmarks", "/llms.txt"} {
		body := get(path).Body.String()
		for _, old := range []string{"/static/rust-cross.json", "/rust/benchmarks#writer", "/rust/benchmarks#quorum", "18 Dec archive", "XXXIX"} {
			if strings.Contains(body, old) {
				t.Errorf("%s still advertises %s", path, old)
			}
		}
	}
	for _, file := range []string{"cross", "writer", "financial", "hyper-history", "engine", "delivery", "cluster", "groups", "io", "pipeline", "parallel", "distributed-http", "quorum-http", "engine-commit", "engine-capacity", "engine-commit-capacity", "engine-recovery"} {
		if get("/static/rust-"+file+".json").Code != 404 {
			t.Errorf("retired report still available: %s", file)
		}
	}
}
