package main

import (
	"math"
	"runtime/metrics"
	"slices"
	"testing"
	"time"
)

func TestSchedulerDelta(t *testing.T) {
	previous := []uint64{0, 200, 100, 10, 5}
	h := &metrics.Float64Histogram{
		Buckets: []float64{math.Inf(-1), 0, .0001, .001, .002, math.Inf(1)},
		Counts:  []uint64{0, 1189, 101, 19, 6},
	}
	got := schedulerDelta(h, previous)
	if got.Samples != 1000 || got.AtLeast1ms != 10 || got.P99FloorUS != 100 || got.P999FloorUS != 1000 {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(previous, h.Counts) || schedulerDelta(h, previous) != (schedulerStats{}) {
		t.Fatal("cumulative observations counted twice")
	}
	h.Counts[4]++
	if got := schedulerDelta(h, previous); got.Samples != 1 || got.P99FloorUS != 2000 || got.P999FloorUS != 2000 {
		t.Fatal(got)
	}
}

func TestBoundaryMisses(t *testing.T) {
	cfg := config{Rate: 100, Workers: 1}
	b := batch{start: time.Now(), slots: make([]transfer, 11)}
	b.slots[9].lag = maxLag
	b.slots[10].lag = maxLag
	w := cfg.summarize(&b, snapshot{}, snapshot{})
	if w.BoundarySlots != 10 || w.BoundaryMissed != 1 || w.Missed != 2 {
		t.Fatal(w)
	}
}
