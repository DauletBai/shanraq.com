package main

import (
	"runtime/metrics"
	"slices"
)

// The runtime samples runnable-to-running transitions across the process.
// Percentiles are inclusive lower bucket edges, never exact request times.
type schedulerStats struct {
	Samples, AtLeast1ms     uint64
	P99FloorUS, P999FloorUS float64
}

type schedulerProbe struct {
	sample   [1]metrics.Sample
	previous []uint64
}

func (p *schedulerProbe) read() schedulerStats {
	p.sample[0].Name = "/sched/latencies:seconds"
	metrics.Read(p.sample[:])
	h := p.sample[0].Value.Float64Histogram()
	if p.previous == nil {
		// Read may reuse the histogram on the next call.
		p.previous = slices.Clone(h.Counts)
		return schedulerStats{}
	}
	return schedulerDelta(h, p.previous)
}

func schedulerDelta(h *metrics.Float64Histogram, previous []uint64) schedulerStats {
	var out schedulerStats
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
