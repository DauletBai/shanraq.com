package observe

import (
	"bufio"
	"fmt"
	"shanraq.com/jethttp/web"
	"strconv"
	"sync/atomic"
	"time"
)

// Each request increments a single bin. Only a scrape computes cumulative counts.
var bounds = [...]time.Duration{time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2500 * time.Millisecond, 5 * time.Second, 10 * time.Second}
var classes = [...]string{"unknown", "1xx", "2xx", "3xx", "4xx", "5xx"}

type counters struct {
	active         atomic.Int64
	nanos, bytes   atomic.Uint64
	statuses       [len(classes)]atomic.Uint64
	bins           [len(bounds) + 1]atomic.Uint64
	panics, aborts atomic.Uint64
	_              [64]byte // Keep frequently updated fields of adjacent shards apart.
}

func (c *counters) record(status int, n int64, d time.Duration, crashed, aborted bool) {
	c.active.Add(-1)
	class := status / 100
	if class < 0 || class >= len(classes) {
		class = 0
	}
	c.statuses[class].Add(1)
	bin := 0
	for bin < len(bounds) && d > bounds[bin] {
		bin++
	}
	c.bins[bin].Add(1)
	c.nanos.Add(uint64(d))
	c.bytes.Add(uint64(n))
	if crashed {
		c.panics.Add(1)
	}
	if aborted {
		c.aborts.Add(1)
	}
}

// Snapshot holds a point-in-time sample. Concurrent requests may complete
// between atomic reads. Status index 0 represents no final HTTP status.
type Snapshot struct {
	InFlight                         int64
	Requests, Bytes, Panics, Aborted uint64
	Status                           [len(classes)]uint64
	DurationSeconds                  float64
}

func (m *Monitor) shard(i int) *counters {
	if i == 0 {
		return &m.counters
	}
	return &m.extra[i-1]
}

func (m *Monitor) Snapshot() Snapshot {
	var s Snapshot
	var ns uint64
	for i := 0; i <= len(m.extra); i++ {
		c := m.shard(i)
		s.InFlight += c.active.Load()
		s.Bytes += c.bytes.Load()
		s.Panics += c.panics.Load()
		s.Aborted += c.aborts.Load()
		ns += c.nanos.Load()
		for j := range s.Status {
			n := c.statuses[j].Load()
			s.Status[j] += n
			s.Requests += n
		}
	}
	s.DurationSeconds = float64(ns) / 1e9
	return s
}

// Metrics exposes Prometheus text format 0.0.4. Mount on a private JetHTTP route.
func (m *Monitor) Metrics(w *web.Response, _ *web.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	out := bufio.NewWriter(w)
	defer out.Flush()
	s := m.Snapshot()
	fmt.Fprintln(out, "# TYPE shanraq_http_requests_total counter")
	for i, name := range classes {
		fmt.Fprintf(out, "shanraq_http_requests_total{class=%q} %d\n", name, s.Status[i])
	}
	fmt.Fprintf(out, "# TYPE shanraq_http_in_flight gauge\nshanraq_http_in_flight %d\n", s.InFlight)
	fmt.Fprintf(out, "# TYPE shanraq_http_response_bytes_total counter\nshanraq_http_response_bytes_total %d\n", s.Bytes)
	fmt.Fprintf(out, "# TYPE shanraq_http_panics_total counter\nshanraq_http_panics_total %d\n", s.Panics)
	fmt.Fprintf(out, "# TYPE shanraq_http_aborted_total counter\nshanraq_http_aborted_total %d\n", s.Aborted)
	const name = "shanraq_http_request_duration_seconds"
	fmt.Fprintln(out, "# TYPE", name, "histogram")
	var count uint64
	for i := range m.counters.bins {
		for j := 0; j <= len(m.extra); j++ {
			count += m.shard(j).bins[i].Load()
		}
		le := "+Inf"
		if i < len(bounds) {
			le = strconv.FormatFloat(bounds[i].Seconds(), 'f', -1, 64)
		}
		fmt.Fprintf(out, "%s_bucket{le=%q} %d\n", name, le, count)
	}
	fmt.Fprintf(out, "%s_sum %g\n%s_count %d\n", name, s.DurationSeconds, name, count)
}
