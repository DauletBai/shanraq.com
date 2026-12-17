package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHandlerGroups(t *testing.T) {
	p := concurrencyProbe{timings: new(handlerTimings)}
	first := p.connection(t.Context(), nil)
	other := p.connection(t.Context(), nil)
	var h http.Handler
	h = p.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/outer" {
			h.ServeHTTP(w, httptest.NewRequestWithContext(first, "GET", "/inner", nil))
			h.ServeHTTP(w, httptest.NewRequestWithContext(other, "GET", "/other", nil))
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(first, "GET", "/outer", nil))
	stats := p.timings.take()
	if !strings.HasPrefix(stats.Solo.describe(), "2 completions") || !strings.HasPrefix(stats.Overlap.describe(), "1 completions") || p.peak.Load() != 2 {
		t.Fatalf("incorrect groups %+v", stats)
	}
	if *p.timings.take() != (handlerStats{}) {
		t.Fatal("completion counted twice")
	}
}

func TestTimingBoundaries(t *testing.T) {
	var h handlerTimings
	for range 99 {
		h.record(1, 5*time.Microsecond)
	}
	h.record(1, 5*time.Microsecond+1)
	h.record(2, 11*time.Millisecond)
	s := h.take()
	if s.Solo.describe() != "100 completions, p99 ≤5 µs" || s.Solo[1] != 1 || s.Overlap.describe() != "1 completions, p99 >10000 µs" {
		t.Fatal(s)
	}
	r := report{Config: config{Protocol: "h2"}, Edge: &edgeInfo{StreamStats: true, MaxStreams: 8, Profiled: true},
		Warmup: window{Handlers: s}, Windows: []window{{Handlers: s, ServerCPUUS: 2500000}}}
	var out strings.Builder
	r.streamSummary(&out)
	for _, want := range []string{"limit 8", "profiling enabled", "100 completions", "1 completions", "CPU 0.500"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestConcurrentTimingSamples(t *testing.T) {
	var h handlerTimings
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10000 {
				h.record(3, time.Microsecond)
			}
		})
	}
	var n uint64
	for range 100 {
		n += h.take().Overlap[0]
	}
	wg.Wait()
	if n+h.take().Overlap[0] != 40000 {
		t.Fatal("lost completion during sampling")
	}
}

func TestEdgeProfiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profiles")
	stop := errors.New("test shutdown")
	if err := profileEdge(dir, func() error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	for _, name := range []string{"cpu", "mutex", "block"} {
		b, err := os.ReadFile(filepath.Join(dir, name+".pprof"))
		if err != nil || len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
			t.Fatalf("invalid %s profile, %v", name, err)
		}
	}
	if err := profileEdge(dir, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal("existing profile directory accepted")
	}
	for _, limit := range []string{"0", "257", "-1"} {
		err := edgeCommand([]string{"-listen", "127.0.0.1:0", "-peer", "127.0.0.1", "-max-streams", limit})
		if err == nil || !strings.Contains(err.Error(), "-max-streams") {
			t.Fatalf("invalid limit %s returned %v", limit, err)
		}
	}
}

func TestLocalHandlerTiming(t *testing.T) {
	var timings handlerTimings
	var h http.Handler
	h = timings.wrapLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/outer" {
			h.ServeHTTP(w, httptest.NewRequest("GET", "/inner", nil))
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/outer", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/single", nil))
	s := timings.take()
	if !strings.HasPrefix(s.Solo.describe(), "2 completions") || !strings.HasPrefix(s.Overlap.describe(), "1 completions") {
		t.Fatal(s)
	}
}

func TestLocalHandlerReplay(t *testing.T) {
	cfg := config{Workers: 1, Rate: 2000, Windows: 1, HandlerStats: true}
	if cfg.validate() == nil {
		t.Fatal("accepted handler timing on an unsupported workload")
	}
	cfg.BufferedJSON = true
	var h handlerTimings
	h.record(1, 2*time.Millisecond)
	h.record(2, 2*time.Millisecond+1)
	r := report{Config: cfg, Windows: []window{{
		Verified: 10000, ServerCPUUS: 1250000, Handlers: h.take(),
		Total: latency{P9999: 301}, RTT: latency{P9999: 300},
	}}}
	path := filepath.Join(t.TempDir(), "local.json")
	var out strings.Builder
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if err := replay(path, &out); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"completions >2 ms: 1 of 2", "Server CPU 0.250", "scheduled p99.99 301.0", "RTT p99.99 300.0"} {
		if !strings.Contains(out.String(), part) {
			t.Fatal(out.String())
		}
	}
	r.Windows[0].Handlers = nil
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if replay(path, &out) == nil {
		t.Fatal("missing handler histograms")
	}
}
