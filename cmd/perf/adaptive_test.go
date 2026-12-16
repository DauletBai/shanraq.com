package main

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
)

// One outstanding request per client. A non-200 or invalid body fails the
// entire run. Keep a single controller through all capacity changes.
func BenchmarkAdaptiveHTTP(b *testing.B) {
	for _, clients := range []int{1, 32, 128} {
		for _, adaptive := range []bool{false, true} {
			b.Run(fmt.Sprintf("clients=%d/adaptive=%t", clients, adaptive), func(b *testing.B) {
				measureAdaptive(b, clients, adaptive, false)
			})
		}
	}
}

func BenchmarkAdaptiveCapacity(b *testing.B) {
	for _, adaptive := range []bool{false, true} {
		b.Run(fmt.Sprintf("adaptive=%t", adaptive), func(b *testing.B) {
			measureAdaptive(b, 32, adaptive, true)
		})
	}
}

func measureAdaptive(b *testing.B, clients int, adaptive, constrained bool) {
	opts := shanraq.AdaptiveOptions{Min: 2, Max: 32, Target: 2 * time.Millisecond, Queue: 128, MaxWait: time.Second}
	if !constrained {
		opts.Min, opts.Max = 128, 256
	}
	limit := shanraq.NewAdaptiveLimit(opts)
	var active, peak atomic.Int64
	var pool atomic.Pointer[chan struct{}]
	var h http.Handler = shanraqRoutes(nil)
	if constrained {
		lookupHandler := h
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := active.Add(1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			slots := *pool.Load()
			slots <- struct{}{}
			time.Sleep(time.Millisecond)
			<-slots
			lookupHandler.ServeHTTP(w, r)
			active.Add(-1)
		})
	}
	if adaptive {
		h = limit.HTTP(h)
	}
	cases, stop, err := start(target{"Shanraq", shanraq.NewServer(h), []workload{lookup}})
	if err != nil {
		b.Fatal(err)
	}
	defer stop()
	c := cases[0]
	phases := []int{8}
	if constrained {
		phases = []int{8, 3, 8}
	}
	slots := make(chan struct{}, phases[0])
	pool.Store(&slots)
	first := time.Now()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	if err := c.request(b.Context(), client); err != nil {
		b.Fatal(err)
	}
	cold := time.Since(first)
	b.ResetTimer()
	for i, cap := range phases {
		slots := make(chan struct{}, cap)
		pool.Store(&slots)
		peak.Store(0)
		s, err := c.measure(b.Context(), settings{Workers: clients, Warmup: clients, Requests: b.N})
		if err != nil {
			b.Fatal(err)
		}
		prefix := ""
		if constrained {
			prefix = fmt.Sprintf("phase%d-", i+1)
			b.ReportMetric(float64(peak.Load()), prefix+"peak")
			if adaptive {
				b.ReportMetric(float64(limit.Stats().Limit), prefix+"limit")
			}
		}
		b.ReportMetric(s.RPS, prefix+"req/s")
		b.ReportMetric(s.P99, prefix+"p99-us")
	}
	b.StopTimer()
	b.ReportMetric(0, "ns/op")
	b.ReportMetric(float64(cold)/1e3, "cold-us")
}
