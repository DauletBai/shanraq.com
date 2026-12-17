package main

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// Compare every rank against a full sort, including very uneven buckets.
func TestExactRanks(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 13))
	for _, n := range []int{1, 999, 1000, 8191, 8192, 8193, 9999, 10000, 10001, 100000, 500000} {
		for shape := range 5 {
			v := make([]time.Duration, n)
			for i := range v {
				switch shape {
				case 0:
					v[i] = time.Duration(rng.Uint64() >> 1)
				case 1:
					v[i] = time.Duration(i % 13)
				case 2:
					v[i] = time.Duration(1<<60) + time.Duration(rng.IntN(512))
				case 3:
					v[i] = time.Duration(n-i) * time.Microsecond
				case 4:
					if i%100 == 0 {
						v[i] = 1<<63 - 1
					}
				}
			}
			sorted := slices.Clone(v)
			slices.Sort(sorted)
			at := func(p int) float64 { return micros(sorted[(n*p-1)/1000]) }
			want := latency{at(500), at(950), at(990), at(999), at(1000), 0}
			if n >= 10000 {
				want.P9999 = micros(sorted[(9999*int64(n)-1)/10000])
			}
			if got := quantiles(v); got != want {
				t.Fatalf("size %d shape %d got %+v want %+v", n, shape, got, want)
			}
			slices.Sort(v)
			if !slices.Equal(v, sorted) {
				t.Fatal("samples changed before combined RTT calculation")
			}
		}
	}
}

func BenchmarkWindowAnalysis(b *testing.B) {
	cfg := config{Workers: 128, Rate: 60000}
	rng := rand.New(rand.NewPCG(2, 9))
	window := batch{start: time.Unix(12345, 0), slots: make([]transfer, 300000)}
	for i := range window.slots {
		window.slots[i] = transfer{time.Duration(rng.IntN(16000)), time.Duration(20000 + rng.IntN(70000))}
	}
	after := snapshot{}
	for i := 75; i > 0; i-- {
		after.Ends = append(after.Ends, window.start.Add(time.Duration(i)*interval/75).UnixNano())
	}
	b.ReportAllocs()
	for b.Loop() {
		if w := cfg.summarize(&window, snapshot{}, after); w.Verified != len(window.slots) {
			b.Fatal(w)
		}
	}
}

func TestOverlappingGCWindows(t *testing.T) {
	cfg := config{Rate: 20000, Workers: 128, Mixed: true}
	b := batch{start: time.Unix(12345, 0), slots: make([]transfer, 20000)}
	var after snapshot
	for i := 100; i > 0; i-- {
		after.Ends = append(after.Ends, b.start.Add(time.Duration(i)*10*time.Millisecond).UnixNano())
	}
	rng := rand.New(rand.NewPCG(3, 1))
	var hits, slowHits int
	for i := range b.slots {
		x := transfer{time.Duration(rng.IntN(12000000)), time.Duration(rng.IntN(8000000))}
		b.slots[i] = x
		if x.lag >= maxLag {
			continue
		}
		start := b.start.Add(cfg.due(i) + x.lag).UnixNano()
		for _, end := range after.Ends {
			if end >= start && end <= start+int64(x.rtt) {
				hits++
				if x.rtt >= 2*time.Millisecond {
					slowHits++
				}
				break
			}
		}
	}
	if w := cfg.summarize(&b, snapshot{}, after); w.WithGCEnd != hits || w.SlowWithGCEnd != slowHits {
		t.Fatal(w)
	}
}
