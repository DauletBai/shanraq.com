package main

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/readhttp"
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

// Keep the controller alive across a capacity loss and recovery. Admission
// must preserve typed dispatch. A fallback or a 503 invalidates the run.
func BenchmarkAdaptiveReadHTTP(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		b.Run(fmt.Sprintf("adaptive=%t", enabled), func(b *testing.B) {
			const workers = 32
			limit := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{
				Min: 2, Max: workers, Target: 2 * time.Millisecond,
				Queue: workers, MaxWait: time.Second,
			})
			var pool atomic.Pointer[chan struct{}]
			var active, peak atomic.Int64
			work := func(ctx context.Context, id string) (item, error) {
				if ctx.Value(http.ServerContextKey) != nil {
					return item{}, fmt.Errorf("unexpected handoff")
				}
				n := active.Add(1)
				for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
				}
				slots := *pool.Load()
				slots <- struct{}{}
				time.Sleep(time.Millisecond)
				<-slots
				active.Add(-1)
				return item{ID: id}, nil
			}
			m := new(shanraq.Mux)
			if enabled {
				shanraq.GetBoundedJSONWithLimit(m, "/items/{id}", limit, work)
			} else {
				shanraq.GetBoundedJSON(m, "/items/{id}", work)
			}
			s := readhttp.NewMixed(shanraq.NewServer(&m.ServeMux), &m.ServeMux)
			cases, stop, err := start(target{"Shanraq", s, []workload{lookup}})
			if err != nil {
				b.Fatal(err)
			}
			defer stop()
			b.ResetTimer()
			for i, capacity := range []int{8, 3, 8} {
				slots := make(chan struct{}, capacity)
				pool.Store(&slots)
				cfg := settings{Workers: workers, Warmup: workers, Requests: b.N}
				sample, err := cases[0].measureWithBaseline(b.Context(), cfg, func() error {
					peak.Store(0)
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
				prefix := fmt.Sprintf("phase%d-", i+1)
				b.ReportMetric(float64(peak.Load()), prefix+"peak")
				b.ReportMetric(sample.RPS, prefix+"req/s")
				b.ReportMetric(sample.P99, prefix+"p99-us")
				if enabled {
					stats := limit.Stats()
					if stats.Active != 0 || stats.Waiting != 0 || stats.Rejected != 0 || stats.Expired != 0 {
						b.Fatalf("unexpected admission stats: %+v", stats)
					}
					b.ReportMetric(float64(stats.Limit), prefix+"limit")
				}
			}
			b.StopTimer()
			b.ReportMetric(0, "ns/op")
		})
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
