package main

import (
	"math/bits"
	"runtime"
	"slices"
	"time"

	"shanraq.com/observe"
)

// Exclude the first cold connection from both distributions.
type handshakes struct {
	Cache             bool
	Full, Resumed     int
	FullUS, ResumedUS latency
}

type report struct {
	Handshakes                         *handshakes `json:",omitempty"`
	TCPUS                              float64     `json:",omitempty"`
	TLSUS                              float64     `json:",omitempty"`
	ConnectUS                          float64     `json:",omitempty"`
	Edge                               *edgeInfo   `json:",omitempty"`
	ServerProcs                        int
	Config                             config
	Revision, Go, Platform, StartedUTC string
	Procs                              int
	FirstUS                            float64
	Warmup                             window
	Windows                            []window
}

type window struct {
	Handlers                             *handlerStats `json:",omitempty"`
	ServerCPUUS                          float64       `json:",omitempty"`
	Tail                                 *tailStats    `json:",omitempty"`
	ClientCPUUS                          float64       `json:",omitempty"`
	PeakPerConn                          int64         `json:",omitempty"`
	UpstreamDials                        uint64        `json:",omitempty"`
	TCP                                  *tcpStats     `json:",omitempty"`
	ClientScheduler, ServerScheduler     observe.SchedulerStats
	AnalysisUS                           float64
	BoundarySlots, BoundaryMissed        int
	Verified, Missed, Large              int
	Total, RTT, Lag, SmallRTT, LargeRTT  latency
	SampleOffsetUS, WorstLagUS           float64
	MaxRTTStartUS                        float64
	MaxRTTWithGCEnd                      bool
	HeapBytes, LiveBytes, AllocatedBytes uint64
	AllocatedObjects                     uint64 `json:",omitempty"`
	Goroutines                           int
	GC                                   int64
	PauseUS                              float64
	WithGCEnd, Slow, SlowWithGCEnd       int
	HistoryTruncated                     bool
}

// Classify verified transfers taking at least 2 ms from scheduled start
// by their largest component. MissedBusy counts skipped slots whose
// previous request alone occupied the worker past the cutoff.
type tailStats struct {
	Busy, Dispatch, RTT, MissedBusy int
}

func (t *tailStats) record(busy, lag, rtt time.Duration) {
	dispatch := lag - busy
	switch {
	case rtt >= max(busy, dispatch):
		t.RTT++
	case busy >= dispatch:
		t.Busy++
	default:
		t.Dispatch++
	}
}

func (t *tailStats) add(x tailStats) {
	t.Busy += x.Busy
	t.Dispatch += x.Dispatch
	t.RTT += x.RTT
	t.MissedBusy += x.MissedBusy
}

// All latency fields are in microseconds. Empty groups have zero values.
type latency struct {
	P50, P95, P99, P999, Max float64
	P9999                    float64 `json:",omitempty"` // Omitted below 10,000 samples.
}

func micros(d time.Duration) float64 { return float64(d) / float64(time.Microsecond) }

// Durations are nonnegative. Keep eight significant bits for indexing.
// Adjacent ranges have adjacent indices, with no rounding of the samples.
func bucket(d time.Duration) int {
	shift := max(0, bits.Len64(uint64(d))-8)
	return shift*128 + int(d>>shift)
}

func quantiles(data []time.Duration) latency {
	n := len(data)
	if n == 0 {
		return latency{}
	}
	// Nearest ranks without multiplying the sample count on 32-bit hosts.
	ranks := [...]int{n - 1 - n/2, n - 1 - n/20, n - 1 - n/100, n - 1 - n/1000, n - 1 - n/10000}
	peak := slices.Max(data)
	if n >= 8192 {
		data = selectBuckets(data, &ranks)
	}
	slices.Sort(data)
	result := latency{P50: micros(data[ranks[0]]), P95: micros(data[ranks[1]]), P99: micros(data[ranks[2]]), P999: micros(data[ranks[3]]), Max: micros(peak)}
	if n >= 10000 {
		result.P9999 = micros(data[ranks[4]])
	}
	return result
}

// Sort only the buckets containing a requested rank. Swap samples into
// the prefix so the combined RTT calculation can still use every value.
func selectBuckets(data []time.Duration, ranks *[5]int) []time.Duration {
	// A positive duration has up to 63 bits, leaving at most 55 shifts.
	var counts [55*128 + 256]int
	for i, d := range data {
		if i&8191 == 0 {
			runtime.Gosched()
		}
		counts[bucket(d)]++
	}
	removed, end, next := 0, 0, 0
	for i, count := range counts {
		end += count
		if next == len(ranks) || ranks[next] >= end {
			removed += count
			continue
		}
		for next < len(ranks) && ranks[next] < end {
			ranks[next] -= removed
			next++
		}
		counts[i] = -1
	}
	k := 0
	for i, d := range data {
		if i&8191 == 0 {
			runtime.Gosched()
		}
		if counts[bucket(d)] < 0 {
			data[k], data[i] = d, data[k]
			k++
		}
	}
	return data[:k]
}

func (cfg config) summarize(b *batch, before, after snapshot) window {
	result := window{
		Handlers:         after.Handlers,
		PeakPerConn:      after.PeakPerConn,
		UpstreamDials:    after.UpstreamDials - before.UpstreamDials,
		AllocatedObjects: after.Objects - before.Objects,
		HeapBytes:        after.Heap, LiveBytes: after.Live, AllocatedBytes: after.Allocated - before.Allocated,
		Goroutines: after.Goroutines, GC: after.Cycles - before.Cycles, PauseUS: micros(after.Pause - before.Pause),
		TCP: delta(before.TCP, after.TCP),
	}
	if after.Handlers != nil && before.ServerCPU >= 0 && after.ServerCPU > before.ServerCPU {
		result.ServerCPUUS = micros(after.ServerCPU - before.ServerCPU)
	}
	// Cross-process GC association uses wall time only. All durations and
	// scheduling decisions use the monotonic clock.
	var ends []int64
	if !after.Remote {
		ends = after.Ends
		result.SampleOffsetUS = micros(time.Duration(after.At - b.start.Add(interval).UnixNano()))
		result.HistoryTruncated = after.Cycles > int64(len(ends)) && (len(ends) == 0 || ends[len(ends)-1] > b.start.UnixNano())
	}
	if cap(b.scratch) < len(b.slots) {
		b.scratch = make([]time.Duration, len(b.slots))
	}
	data := b.scratch[:0]
	// Slots are ordered by scheduled start, even when dispatches and
	// completions race. GC ends are newest first.
	oldest := len(ends) - 1
	base := b.start.UnixNano()
	var worst time.Duration
	for i, x := range b.slots {
		if i&8191 == 0 {
			runtime.Gosched()
		}
		due := cfg.due(i)
		if due < 100*time.Millisecond {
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
		scheduled := base + int64(due)
		for oldest >= 0 && ends[oldest] < scheduled {
			oldest--
		}
		start := scheduled + int64(x.lag)
		k := oldest
		for k >= 0 && ends[k] < start {
			k--
		}
		hit := k >= 0 && ends[k] <= start+int64(x.rtt)
		if x.rtt > worst {
			worst = x.rtt
			result.MaxRTTStartUS = micros(due + x.lag)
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
	if len(b.tails) != 0 {
		result.Tail = new(tailStats)
		for _, t := range b.tails {
			result.Tail.add(t)
		}
	}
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
