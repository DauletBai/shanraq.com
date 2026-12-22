package rate

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRotation(t *testing.T) {
	want := []int{100000, 200000, 300000, 400000}
	var columns [4][]int
	for round := range 4 {
		order := Rates(round)
		for i, n := range order {
			columns[i] = append(columns[i], n)
		}
		slices.Sort(order[:])
		if !slices.Equal(order[:], want) {
			t.Fatalf("round %d: %v", round, order)
		}
	}
	for i, c := range columns {
		slices.Sort(c)
		if !slices.Equal(c, want) {
			t.Fatalf("position %d: %v", i, c)
		}
	}
}

func TestAbsoluteSchedule(t *testing.T) {
	w := New(300000)
	for i, expected := range map[int]time.Duration{0: 0, 1: 3333, 3: 10000, 150000: time.Second / 2, 299999: 999996666} {
		if got := w.due(i); got != expected {
			t.Fatalf("due(%d) = %s, want %s", i, got, expected)
		}
	}
}

func TestWindowAccounting(t *testing.T) {
	w := New(5)
	w.slots[0] = slot{2 * time.Millisecond, 10 * time.Millisecond}
	w.slots[1] = slot{MaxLag, 0}
	// Slot 2 expired before it could be assigned. Slot 4 completes at
	// exactly the end of the half-open one-second interval.
	w.slots[3] = slot{time.Millisecond, time.Millisecond * 5}
	w.slots[4] = slot{3 * time.Millisecond, 200 * time.Millisecond}
	want := Result{Verified: 3, InWindow: 2, Within10ms: 2, Expired: 1, WokeLate: 1,
		Lag99: 3 * time.Millisecond, RTT99: 197 * time.Millisecond, P50: 10 * time.Millisecond,
		P99: 200 * time.Millisecond, P999: 200 * time.Millisecond, P9999: 200 * time.Millisecond}
	if got := w.Result(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestNearestRank(t *testing.T) {
	w := New(10000)
	for i := range w.slots {
		w.slots[i].total = time.Duration(len(w.slots) - i)
	}
	r := w.Result()
	if r.P50 != 5000 || r.P99 != 9900 || r.P999 != 9990 || r.P9999 != 9999 {
		t.Fatalf("%+v", r)
	}
}

func TestExpiredNeverSent(t *testing.T) {
	w := New(100)
	w.start = time.Now().Add(-2 * time.Second)
	w.Run(func() { t.Fatal("sent past cutoff") })
	if r := w.Result(); r != (Result{Expired: 100}) {
		t.Fatalf("%+v", r)
	}
}

func TestConcurrentTickets(t *testing.T) {
	// Leave just the last few tickets in the future so a slow test
	// machine may legitimately miss some or all of them.
	w := New(1000)
	w.start = time.Now().Add(-950 * time.Millisecond)
	var sent atomic.Int64
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { w.Run(func() { sent.Add(1) }) })
	}
	group.Wait()
	r := w.Result()
	if int(sent.Load()) != r.Verified || r.Verified+r.WokeLate+r.Expired != 1000 || r.Expired < 940 {
		t.Fatalf("sent=%d result=%+v", sent.Load(), r)
	}
}

func TestSustainedDoesNotResetAtSecondBoundary(t *testing.T) {
	w := NewSustained(10)
	if len(w.slots) != 50 || w.due(10) != time.Second || w.due(49) != 4900*time.Millisecond {
		t.Fatal("wrong sustained cadence")
	}
	w.slots[9].total = 101 * time.Millisecond
	w.slots[10].total = 3 * time.Millisecond
	w.slots[49].total = 100 * time.Millisecond
	if r := w.Result(); r.Verified != 3 || r.InWindow != 2 || r.Within10ms != 1 || r.Expired != 47 {
		t.Fatalf("%+v", r)
	}
}

func BenchmarkSustainedResult(b *testing.B) {
	w := NewSustained(400000)
	for i := range w.slots {
		lag := time.Duration(i*17%1000) * time.Microsecond
		w.slots[i] = slot{lag, lag + time.Duration(i%500+1)*time.Microsecond}
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := w.Result(); got.Verified != len(w.slots) {
			b.Fatal(got)
		}
	}
}

func TestIsolationSchedule(t *testing.T) {
	want := []int{200000, 225000, 250000, 275000, 300000, 325000, 350000}
	for round := range 4 {
		order := IsolationRates(round)
		if round%2 == 0 {
			reverse := IsolationRates(round + 1)
			slices.Reverse(reverse)
			if !slices.Equal(order, reverse) {
				t.Fatal("unmatched sweep", round)
			}
		}
		slices.Sort(order)
		if !slices.Equal(order, want) {
			t.Fatal("unexpected rates", order)
		}
		if s, c := CPUSet("shared", round); s != "0-5" || c != "0-5" {
			t.Fatal("unexpected shared mask", s, c)
		}
		s, c := CPUSet("split", round)
		if round < 2 && (s != "0-1" || c != "2-5") || round >= 2 && (s != "4-5" || c != "0-3") {
			t.Fatal("unexpected split mask", s, c)
		}
	}
	if IsolationRates(0)[3] == IsolationRates(2)[3] {
		t.Fatal("midpoint did not rotate")
	}
}

func TestReadinessSchedule(t *testing.T) {
	want := []int{100000, 125000, 150000, 175000, 200000}
	for round := range 4 {
		order := ReadinessRates(round)
		reversed := ReadinessRates(round ^ 1)
		slices.Reverse(reversed)
		if !slices.Equal(order, reversed) {
			t.Fatalf("unmatched sweep at round %d", round)
		}
		slices.Sort(order)
		if !slices.Equal(order, want) {
			t.Fatalf("unexpected rates %v", order)
		}
	}
	if ReadinessRates(0)[2] == ReadinessRates(2)[2] {
		t.Fatal("midpoint did not rotate")
	}
}
