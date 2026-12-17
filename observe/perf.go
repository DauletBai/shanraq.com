//go:build shanraq_perf

package observe

import (
	"math/rand/v2"
	"time"
)

// BenchmarkRequest provides the same ID generator and aggregate counters
// to non-net/http benchmark adapters without a request conversion.
type BenchmarkRequest struct {
	start time.Time
	count *counters
}

func (m *Monitor) BeginBenchmarkRequest() (BenchmarkRequest, string) {
	b := BenchmarkRequest{time.Now(), m.shard(rand.IntN(len(m.extra) + 1))}
	b.count.active.Add(1)
	// Use exactly the same reservation as the monitored net/http adapters.
	// Only the ID cursor changes. No writer or request is installed here.
	rec := responsePool.Get().(*response)
	id := rec.nextID()
	responsePool.Put(rec)
	return b, id
}

func (b BenchmarkRequest) Finish(status, size int, crashed bool) {
	b.count.record(status, int64(size), time.Since(b.start), crashed, false)
}

// BenchmarkRequestID generates the same ID without enabling metrics.
func BenchmarkRequestID() string { return takeIDs(1) }
