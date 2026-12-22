//go:build alloccheck && !race

package main

import (
	"context"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/security"
	"shanraq.com/view"
)

// Reuse the sink to isolate the handler. The server owns the map growth
// and the snapshot it makes at WriteHeader, measured by the TCP benchmark.
func TestBufferedLengthAllocationBudget(t *testing.T) {
	ctx := context.WithValue(t.Context(), http.ServerContextKey, new(http.Server))
	r := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
	payload := strings.Repeat("a", (16<<10)-2)
	for _, code := range []int{200, 201, 202} {
		h := shanraq.Handler(config.HTTP{}, shanraq.JSON(code, func(*http.Request) (string, error) {
			return payload, nil
		}))
		w := &sink{make(http.Header)}
		got := testing.AllocsPerRun(500, func() {
			clear(w.header)
			h.ServeHTTP(w, r)
		})
		if got > 2 || w.header.Get("Content-Length") != "16384" {
			t.Fatalf("status %d: %.2f allocations, budget 2, length %q", code, got, w.header.Get("Content-Length"))
		}
	}
}

// Keep transport costs out of the handler budget. The independent benchmark
// measures the whole server, including the socket and HTTP parser.
func TestHandlerAllocationBudget(t *testing.T) {
	mux := shanraqRoutes(make([]item, 20))
	bounded := new(shanraq.Mux)
	limit := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{Min: 1, Max: 8, Target: time.Millisecond})
	shanraq.GetBoundedJSONWithLimit(bounded, "/items/{id}", limit, func(_ context.Context, id string) (item, error) {
		return item{id}, nil
	})
	m := observe.New(observe.Options{})
	page := view.StaticHTML(template.Must(template.New("page").Parse("ready")), "page", nil)
	body := strings.Repeat("a", 64<<10)
	stream := m.Measure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.CopyN(w, strings.NewReader(body), int64(len(body))); err != nil {
			t.Fatal(err)
		}
	}))
	for _, tc := range []struct {
		name, path string
		h          http.Handler
		limit      float64
	}{
		{"Lookup", "/items/42", mux, 2},
		{"Limited", "/items/42", shanraq.LimitConcurrency(1)(mux), 2},
		{"Adaptive", "/items/42", shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{
			Min: 1, Max: 8, Target: time.Millisecond,
		}).HTTP(mux), 2},
		{"GetJSON", "/items/42", lookupMux(), 2},
		{"AdaptiveBoundedJSON", "/items/42", bounded, 2},
		{"MonitoredLookup", "/items/42", shanraq.Handler(config.HTTP{Production: true, AllowedHosts: []string{"example.com"}}, lookupMux()), 2},
		{"LookupMiss", "/missing/42", shanraq.Handler(config.HTTP{}, lookupMux()), 15},
		{"LookupRedirect", "/items//42", shanraq.Handler(config.HTTP{}, lookupMux()), 14},
		{"MixedLookup", "/items/42", shanraq.Handler(config.HTTP{}, mixedMux()), 2},
		{"MixedJSON", "/other/42", shanraq.Handler(config.HTTP{}, mixedMux()), 3},
		{"ProtectedGetJSON", "/items/42", m.HTTP(security.Protect(lookupMux())), 3},
		{"List", "/items", mux, 1},
		{"Metrics", "/items/42", m.Measure(mux), 2},
		{"Monitor", "/items/42", m.HTTP(mux), 3},
		{"ProtectedMonitor", "/items/42", m.HTTP(security.Protect(mux)), 3},
		{"JSON64K", "/data", shanraq.JSON(200, func(*http.Request) (string, error) { return body[:len(body)-2], nil }), 1},
		{"StaticHTML", "/", page, 1},
		{"StreamCopy", "/file", stream, 3},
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
