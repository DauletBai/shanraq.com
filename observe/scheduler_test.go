package observe

import (
	"math"
	"runtime/metrics"
	"slices"
	"sync"
	"testing"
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
	if !slices.Equal(previous, h.Counts) || schedulerDelta(h, previous) != (SchedulerStats{}) {
		t.Fatal("cumulative observations counted twice")
	}
	h.Counts[4]++
	if got := schedulerDelta(h, previous); got.Samples != 1 || got.P99FloorUS != 2000 || got.P999FloorUS != 2000 {
		t.Fatal(got)
	}
}

func TestConcurrentSchedulerSamples(t *testing.T) {
	var p SchedulerProbe
	if got := p.Sample(); got != (SchedulerStats{}) {
		t.Fatal("first sample should only set the baseline")
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 20 {
				s := p.Sample()
				if s.AtLeast1ms > s.Samples || s.P99FloorUS < 0 || s.P999FloorUS < s.P99FloorUS {
					t.Errorf("bad scheduler delta %+v", s)
				}
			}
		})
	}
	group.Wait()
}

func TestSchedulerStraddlingThreshold(t *testing.T) {
	h := &metrics.Float64Histogram{
		Buckets: []float64{0, .0009, .0011, math.Inf(1)},
		Counts:  []uint64{0, 100, 2},
	}
	if got := schedulerDelta(h, make([]uint64, 3)); got.AtLeast1ms != 2 || got.Samples != 102 {
		t.Fatal(got)
	}
}
