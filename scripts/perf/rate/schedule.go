// Package rate drives fixed-rate HTTP arrivals on warm sockets.
package rate

import (
	"slices"
	"sync/atomic"
	"time"
)

const (
	SustainedSeconds = 5
	Workers          = 1024
	MaxLag           = 10 * time.Millisecond
)

// Rotate all four rates through all four sweep positions. Reverse route
// order in the second pair of rounds, independently of the adapter order.
func Rates(round int) [4]int {
	order := [4]int{1, 2, 4, 3}
	var rates [4]int
	for i, n := range order {
		rates[i] = ((n-1+round)%4 + 1) * 100000
	}
	return rates
}

// IsolationRates pairs each sweep with its reverse, with a rotation for
// the second pair so the midpoint does not always see the same rate.
func IsolationRates(round int) []int {
	levels := []int{200000, 300000, 225000, 350000, 250000, 325000, 275000}
	return sweep(levels, round)
}

// ReadinessRates probes latency at moderate loads on paired server builds.
func ReadinessRates(round int) []int {
	return sweep([]int{100000, 175000, 125000, 200000, 150000}, round)
}

func sweep(levels []int, round int) []int {
	if round >= 2 {
		mid := len(levels) / 2
		levels = append(levels[mid:], levels[:mid]...)
	}
	if round%2 == 1 {
		slices.Reverse(levels)
	}
	return levels
}

// CPUSet is the effective Linux CPU list expected for each placement.
func CPUSet(placement string, round int) (server, client string) {
	if placement == "shared" {
		return "0-5", "0-5"
	}
	if placement != "split" {
		return "", ""
	}
	if round < 2 {
		return "0-1", "2-5"
	}
	return "4-5", "0-3"
}

type slot struct {
	lag, total time.Duration
}

type Window struct {
	start     time.Time
	next      atomic.Int64
	slots     []slot
	perSecond int
}

func New(target int) *Window {
	return newWindow(target, 1)
}

// NewSustained keeps one epoch and one queue across second boundaries.
func NewSustained(target int) *Window {
	return newWindow(target, SustainedSeconds)
}

func newWindow(target, seconds int) *Window {
	return &Window{perSecond: target, slots: make([]slot, target*seconds)}
}

// Start publishes the epoch before the caller releases the worker barrier.
func (w *Window) Start() { w.start = time.Now() }

func (w *Window) due(i int) time.Duration {
	return time.Duration(int64(i) * int64(time.Second) / int64(w.perSecond))
}

// Run is called by each socket owner. A ticket has exactly one writer.
// Successful requests, missed starts and slow replies never shift the clock.
func (w *Window) Run(exchange func()) {
	for {
		i := int(w.next.Add(1) - 1)
		if i >= len(w.slots) {
			return
		}
		due := w.start.Add(w.due(i))
		now := time.Now()
		if now.Sub(due) >= MaxLag {
			// A free worker first checked this ticket past the cutoff.
			continue
		}
		for now.Before(due) {
			time.Sleep(due.Sub(now))
			now = time.Now()
		}
		lag := now.Sub(due)
		w.slots[i].lag = lag
		if lag >= MaxLag {
			// The worker had claimed its ticket but woke too late.
			continue
		}
		exchange()
		w.slots[i].total = time.Since(due)
	}
}

type Result struct {
	Verified, InWindow, Within10ms, Expired, WokeLate int
	Lag99, RTT99, P50, P99, P999, P9999               time.Duration
}

// Use nearest rank on completed requests only. Count every missed start
// separately so shedding more work cannot improve the on-time fraction.
func (w *Window) Result() Result {
	var r Result
	if len(w.slots) == 0 {
		return r
	}
	// Sort one metric at a time after the workers finish. A five-second
	// window at 400k/s would otherwise allocate three 16 MB arrays.
	samples := make([]time.Duration, 0, len(w.slots))
	end := w.due(len(w.slots))
	for i, s := range w.slots {
		switch {
		case s.lag >= MaxLag:
			r.WokeLate++
		case s.total == 0:
			r.Expired++
		default:
			r.Verified++
			if w.due(i)+s.total < end {
				r.InWindow++
			}
			if s.total <= 10*time.Millisecond {
				r.Within10ms++
			}
			samples = append(samples, s.total)
		}
	}
	if r.Verified == 0 {
		return r
	}
	slices.Sort(samples)
	n := r.Verified
	p99 := n - 1 - n/100
	r.P50 = samples[(n-1)/2]
	r.P99 = samples[p99]
	r.P999 = samples[n-1-n/1000]
	r.P9999 = samples[n-1-n/10000]
	percentile99 := func(metric func(slot) time.Duration) time.Duration {
		samples = samples[:0]
		for _, s := range w.slots {
			if s.total != 0 && s.lag < MaxLag {
				samples = append(samples, metric(s))
			}
		}
		slices.Sort(samples)
		return samples[p99]
	}
	r.Lag99 = percentile99(func(s slot) time.Duration { return s.lag })
	r.RTT99 = percentile99(func(s slot) time.Duration { return s.total - s.lag })
	return r
}
