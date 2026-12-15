package observe

import (
	"runtime/metrics"
	"slices"
	"sync"
)

// SchedulerStats reports sampled runnable-to-running waits across this process.
// P99FloorUS and P999FloorUS are the lower edges of the corresponding
// runtime histogram buckets in microseconds. AtLeast1ms counts only samples
// in buckets entirely at or above one millisecond.
type SchedulerStats struct {
	Samples, AtLeast1ms     uint64
	P99FloorUS, P999FloorUS float64
}

// SchedulerProbe measures scheduler delays between successive samples.
// The zero value is ready to use. Calls are serialized and share one
// baseline. Use separate probes for independent consumers. Do not copy
// a probe after first use.
type SchedulerProbe struct {
	mu       sync.Mutex
	sample   [1]metrics.Sample
	previous []uint64
}

// Sample advances the baseline and returns interval statistics. The first
// call establishes the baseline and returns zero statistics. A probe has
// no worker goroutines and performs no work between calls.
func (p *SchedulerProbe) Sample() SchedulerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sample[0].Name = "/sched/latencies:seconds"
	metrics.Read(p.sample[:])
	h := p.sample[0].Value.Float64Histogram()
	if p.previous == nil {
		// Read may reuse the histogram on the next call.
		p.previous = slices.Clone(h.Counts)
		return SchedulerStats{}
	}
	return schedulerDelta(h, p.previous)
}

func schedulerDelta(h *metrics.Float64Histogram, previous []uint64) SchedulerStats {
	var out SchedulerStats
	for i, count := range h.Counts {
		n := count - previous[i]
		out.Samples += n
		if h.Buckets[i] >= .001 {
			out.AtLeast1ms += n
		}
	}
	// Walk down from the tail. Even a bucket straddling 1 ms must
	// stay out of AtLeast1ms because its observations can be shorter.
	var above uint64
	for i := len(h.Counts) - 1; i >= 0; i-- {
		prev := above
		above += h.Counts[i] - previous[i]
		previous[i] = h.Counts[i]
		lower := max(0, h.Buckets[i]*1e6)
		if above > out.Samples/1000 && prev <= out.Samples/1000 {
			out.P999FloorUS = lower
		}
		if above > out.Samples/100 && prev <= out.Samples/100 {
			out.P99FloorUS = lower
		}
	}
	return out
}
