package main

import (
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Each published route is immutable. Requests completing after a shift
// record their results on the stage they started on.
type route struct {
	live  *backend
	stage *stage
}

type stage struct {
	metrics
	baseline  *metrics
	id        string
	candidate *backend
	percent   int
	cursor    atomic.Uint64
	probes    atomic.Uint64
}

type metrics struct {
	mu              sync.Mutex
	count, failures int64
	latency         map[int64]int64
}

func (r *router) command(args []string) string {
	const conflict = "unchanged"
	if len(args) == 2 && r.change(args[0], args[1]) {
		return "ok"
	}
	if len(args) != 6 || args[0] != "canary-v1" && args[0] != "canary-v2" {
		return conflict
	}
	from, to, id, action, weight := args[1], args[2], args[3], args[4], args[5]
	if b, err := hex.DecodeString(id); err != nil || len(b) != 16 {
		return conflict
	}
	a := r.active.Load()
	next := r.green
	if a.live == next {
		next = r.blue
	}
	adaptive := args[0] == "canary-v2"
	if a.live.id != from || next.id != to || a.stage != nil && (a.stage.id != id || adaptive != (a.stage.baseline != nil)) {
		return conflict
	}
	replacement := &route{live: a.live}
	switch action {
	case "step":
		prev := 0
		if a.stage != nil {
			prev = a.stage.percent
		}
		pct := map[int]int{0: 5, 5: 25, 25: 50, 50: 100}[prev]
		if pct == 0 || fmt.Sprint(pct) != weight {
			return conflict
		}
		replacement.stage = &stage{id: id, candidate: next, percent: pct}
		if adaptive {
			replacement.stage.baseline = &metrics{}
		}
	case "stats":
		if a.stage == nil || fmt.Sprint(a.stage.percent) != weight {
			return conflict
		}
		return a.stage.sample()
	case "commit":
		if a.stage == nil || a.stage.percent != 100 || weight != "100" {
			return conflict
		}
		replacement.live = next
	case "abort":
		if a.stage == nil || weight != "0" {
			return conflict
		}
	default:
		return conflict
	}
	if !r.active.CompareAndSwap(a, replacement) {
		return conflict
	}
	return "ok"
}

// A reverse proxy writes the final status explicitly before copying the body.
type measuredResponse struct {
	http.ResponseWriter
	status int
}

func (w *measuredResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *measuredResponse) WriteHeader(status int) {
	if status >= 200 || status == 101 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (s *stage) serve(w http.ResponseWriter, req *http.Request, live *backend) {
	probe := req.URL.Path == "/healthz" || req.URL.Path == "/readyz" || req.UserAgent() == "shnrq-probe/1"
	cursor := &s.cursor
	if probe {
		cursor = &s.probes
	}
	// Spread the requested share evenly over each 100 eligible requests.
	target, counters := s.candidate, &s.metrics
	if cursor.Add(uint64(s.percent))%100 >= uint64(s.percent) {
		target, counters = live, s.baseline
	}
	if probe || counters == nil {
		target.proxy.ServeHTTP(w, req)
		return
	}
	start := time.Now()
	out := &measuredResponse{ResponseWriter: w}
	completed := false
	defer func() {
		counters.record(time.Since(start), !completed || out.status >= 500)
	}()
	target.proxy.ServeHTTP(out, req)
	completed = true
}

func (s *metrics) record(elapsed time.Duration, failed bool) {
	ms := max(int64(1), (elapsed + time.Millisecond - 1).Milliseconds())
	s.mu.Lock()
	if s.latency == nil {
		s.latency = make(map[int64]int64)
	}
	s.count++
	if failed {
		s.failures++
	}
	s.latency[ms]++
	s.mu.Unlock()
}

func (s *stage) sample() string {
	line := fmt.Sprintf("%s %d %s", s.id, s.percent, s.metrics.sample())
	if s.baseline != nil {
		line += " " + s.baseline.sample()
	}
	return line
}

// Report a nearest-rank p95 without retaining individual requests.
func (s *metrics) sample() string {
	s.mu.Lock()
	count, failures, histogram := s.count, s.failures, maps.Clone(s.latency)
	s.mu.Unlock()
	rank := count - count/20
	var p95 int64
	for _, ms := range slices.Sorted(maps.Keys(histogram)) {
		rank -= histogram[ms]
		if rank <= 0 {
			p95 = ms
			break
		}
	}
	return fmt.Sprintf("%d %d %d", count, failures, p95)
}
