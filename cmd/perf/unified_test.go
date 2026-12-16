package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
)

func lookupMux() *shanraq.Mux {
	m := new(shanraq.Mux)
	shanraq.GetJSON(m, "/items/{id}", func(_ context.Context, id string) (item, error) {
		return item{id}, nil
	})
	return m
}

// Exercise the same application middleware as Run, including the request ID.
func BenchmarkUnifiedHandler(b *testing.B) {
	for _, tc := range []struct {
		name string
		m    *shanraq.Mux
	}{{"JSON", shanraqRoutes(nil)}, {"GetJSON", lookupMux()}} {
		b.Run(tc.name, func(b *testing.B) {
			h := shanraq.Handler(config.HTTP{Production: true, AllowedHosts: []string{"example.com"}}, tc.m)
			base := httptest.NewRequest("GET", lookup.path, nil)
			check := httptest.NewRecorder()
			h.ServeHTTP(check, base.Clone(b.Context()))
			if check.Code != 200 || check.Body.String() != lookup.want || check.Header().Get("X-Request-Id") == "" {
				b.Fatal("unexpected lookup response")
			}
			w := &sink{make(http.Header)}
			r := new(http.Request)
			b.ReportAllocs()
			for b.Loop() {
				*r = *base
				clear(w.header)
				h.ServeHTTP(w, r)
			}
		})
	}
}

// Run with a fixed batch size. Cold includes the first connection and
// validated reply. Warm uses a separate client pool and one warmup per worker.
func BenchmarkUnifiedHTTP(b *testing.B) {
	for _, clients := range []int{1, 32, 128} {
		b.Run(fmt.Sprintf("clients=%d", clients), func(b *testing.B) {
			benchmarkHTTP(b, clients, lookupMux(), lookup)
		})
	}
}

func benchmarkHTTP(b *testing.B, clients int, routes http.Handler, test workload) {
	h := shanraq.Handler(config.HTTP{}, routes)
	cases, stop, err := start(target{"Shanraq", shanraq.NewServer(h), []workload{test}})
	if err != nil {
		b.Fatal(err)
	}
	defer stop()
	c := cases[0]
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	started := time.Now()
	if err := c.request(b.Context(), client); err != nil {
		b.Fatal(err)
	}
	cold := time.Since(started)
	s, err := c.measure(b.Context(), settings{Workers: clients, Warmup: clients, Requests: b.N})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(0, "ns/op")
	b.ReportMetric(float64(cold)/1e3, "cold-us")
	b.ReportMetric(s.RPS, "req/s")
	b.ReportMetric(s.P99, "p99-us")
}
