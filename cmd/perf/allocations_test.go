//go:build alloccheck && !race

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"shanraq.com"
	"shanraq.com/observe"
	"shanraq.com/security"
)

// Keep transport costs out of the handler budget. The independent benchmark
// measures the whole server, including the socket and HTTP parser.
func TestHandlerAllocationBudget(t *testing.T) {
	mux := shanraqRoutes(make([]item, 20))
	m := observe.New(observe.Options{})
	for _, tc := range []struct {
		name, path string
		h          http.Handler
		limit      float64
	}{
		{"Lookup", "/items/42", mux, 2},
		{"Limited", "/items/42", shanraq.LimitConcurrency(1)(mux), 2},
		{"List", "/items", mux, 1},
		{"Metrics", "/items/42", m.Measure(mux), 2},
		{"Monitor", "/items/42", m.HTTP(mux), 5},
		{"ProtectedMonitor", "/items/42", m.HTTP(security.Protect(mux)), 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := httptest.NewRequest("GET", tc.path, nil)
			w := &sink{make(http.Header)}
			r := new(http.Request)
			got := testing.AllocsPerRun(1000, func() {
				*r = *base
				clear(w.header)
				tc.h.ServeHTTP(w, r)
			})
			if got > tc.limit {
				t.Fatalf("got %.2f allocations per handler call, budget %.0f", got, tc.limit)
			}
		})
	}
}
