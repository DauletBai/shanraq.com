package main

import (
	"net/http/httptest"
	"shanraq.com"
	"strings"
	"testing"
)

func TestDockerSnapshot(t *testing.T) {
	data := dockerSnapshot()
	if len(data.Comparison) != 4 || len(data.Paired) != 24 {
		t.Fatal("incomplete Docker results")
	}
	for _, g := range data.Comparison {
		seen := map[string]bool{}
		last := int(^uint(0) >> 1)
		for _, r := range g.Rows {
			if r.Server == "" || seen[r.Server] || r.RPS > last || r.RPS <= 0 || r.CPU <= 0 || r.P50 <= 0 || r.P99 < r.P50 {
				t.Fatalf("invalid result %+v", r)
			}
			seen[r.Server] = true
			last = r.RPS
		}
		if len(seen) != 10 {
			t.Fatal("incomplete adapter list")
		}
	}
	h := routes(t.Context(), new(shanraq.Mux))
	for path, want := range map[string]string{"/benchmarks": "142,272", "/static/docker-m2-20261220.json": "142272"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing Docker snapshot on %s", path)
		}
	}
}
