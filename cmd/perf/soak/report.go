package main

import (
	"slices"
	"sort"
	"time"
)

type report struct {
	ServerProcs                        int
	Config                             config
	Revision, Go, Platform, StartedUTC string
	Procs                              int
	FirstUS                            float64
	Warmup                             window
	Windows                            []window
}

type window struct {
	ClientScheduler, ServerScheduler     schedulerStats
	AnalysisUS                           float64
	BoundarySlots, BoundaryMissed        int
	Verified, Missed, Large              int
	Total, RTT, Lag, SmallRTT, LargeRTT  latency
	SampleOffsetUS, WorstLagUS           float64
	MaxRTTStartUS                        float64
	MaxRTTWithGCEnd                      bool
	HeapBytes, LiveBytes, AllocatedBytes uint64
	Goroutines                           int
	GC                                   int64
	PauseUS                              float64
	WithGCEnd, Slow, SlowWithGCEnd       int
	HistoryTruncated                     bool
}

// All latency fields are in microseconds. Empty groups have zero values.
type latency struct {
	P50, P95, P99, P999, Max float64
}

func micros(d time.Duration) float64 { return float64(d) / float64(time.Microsecond) }

func quantiles(data []time.Duration) latency {
	if len(data) == 0 {
		return latency{}
	}
	slices.Sort(data)
	at := func(p int) float64 { return micros(data[(p*len(data)-1)/1000]) }
	return latency{at(500), at(950), at(990), at(999), at(1000)}
}

func (cfg config) summarize(b *batch, before, after snapshot) window {
	result := window{
		HeapBytes: after.Heap, LiveBytes: after.Live, AllocatedBytes: after.Allocated - before.Allocated,
		Goroutines: after.Goroutines, GC: after.Cycles - before.Cycles, PauseUS: micros(after.Pause - before.Pause),
		SampleOffsetUS: micros(time.Duration(after.At - b.start.Add(interval).UnixNano())),
	}
	// Cross-process GC association uses wall time only. All durations and
	// scheduling decisions use the monotonic clock.
	ends := after.Ends
	result.HistoryTruncated = after.Cycles > int64(len(ends)) && (len(ends) == 0 || ends[len(ends)-1] > b.start.UnixNano())
	data := make([]time.Duration, 0, len(b.slots))
	var worst time.Duration
	for i, x := range b.slots {
		if cfg.due(i) < 100*time.Millisecond {
			result.BoundarySlots++
			if x.lag >= maxLag {
				result.BoundaryMissed++
			}
		}
		result.WorstLagUS = max(result.WorstLagUS, micros(x.lag))
		if x.lag >= maxLag {
			result.Missed++
			continue
		}
		result.Verified++
		if cfg.large(i) {
			result.Large++
		}
		data = append(data, x.lag+x.rtt)
		start := b.start.Add(cfg.due(i) + x.lag).UnixNano()
		k := sort.Search(len(ends), func(k int) bool { return ends[k] <= start+int64(x.rtt) })
		hit := k < len(ends) && ends[k] >= start
		if x.rtt > worst {
			worst = x.rtt
			result.MaxRTTStartUS = micros(cfg.due(i) + x.lag)
			result.MaxRTTWithGCEnd = hit
		}
		if hit {
			result.WithGCEnd++
		}
		if x.rtt >= 2*time.Millisecond {
			result.Slow++
			if hit {
				result.SlowWithGCEnd++
			}
		}
	}
	result.Total = quantiles(data)
	data = data[:0]
	for _, x := range b.slots {
		if x.lag < maxLag {
			data = append(data, x.lag)
		}
	}
	result.Lag = quantiles(data)
	// Partition the scratch slice by body size, then reuse it for the
	// combined distribution. Only verified responses enter percentiles.
	small, large := 0, result.Verified
	data = data[:result.Verified]
	for i, x := range b.slots {
		if x.lag >= maxLag {
			continue
		}
		if cfg.large(i) {
			large--
			data[large] = x.rtt
		} else {
			data[small] = x.rtt
			small++
		}
	}
	result.SmallRTT = quantiles(data[:small])
	result.LargeRTT = quantiles(data[large:])
	result.RTT = result.SmallRTT
	if result.Large > 0 {
		result.RTT = quantiles(data)
	}
	return result
}
