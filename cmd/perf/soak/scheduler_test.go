package main

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPacingBounds(t *testing.T) {
	cfg := config{Workers: 1, Rate: 100, Windows: 1}
	for _, lead := range []time.Duration{-1, 0, 250 * time.Microsecond, time.Millisecond, time.Millisecond + 1} {
		cfg.Lead = lead
		want := lead >= 0 && lead <= time.Millisecond
		if (cfg.validate() == nil) != want {
			t.Fatalf("unexpected validation for %s", lead)
		}
		if want {
			due := time.Now().Add(lead)
			if start, err := cfg.waitUntil(due); err != nil || start.Before(due) {
				t.Fatalf("wait with lead %s returned %v, %v", lead, start, err)
			}
		}
	}
}

func TestLinuxTimer(t *testing.T) {
	cfg := config{Workers: 32, Rate: 6000, Windows: 1, Nanosleep: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	due := time.Now().Add(time.Millisecond)
	start, err := cfg.waitUntil(due)
	if runtime.GOOS == "linux" {
		if err != nil || start.Before(due) {
			t.Fatalf("Linux timer returned %v, %v", start, err)
		}
	} else if !errors.Is(err, errLinuxTimer) {
		t.Fatal("expected an unsupported timer error")
	}
	cfg.Workers++
	if cfg.validate() == nil {
		t.Fatal("accepted too many OS threads")
	}
	cfg.Workers--
	cfg.Lead = 1
	if cfg.validate() == nil {
		t.Fatal("accepted conflicting timers")
	}
}

func TestPacedMissesAcrossWindows(t *testing.T) {
	cfg := config{Workers: 1, Rate: 1000, Windows: 1, Lead: time.Millisecond}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	b := batch{start: time.Now().Add(-time.Second), slots: make([]transfer, 3), tails: make([]tailStats, 1)}
	c := client{Conn: conn, finished: b.start.Add(maxLag + time.Millisecond)}
	for _, want := range []int{2, 0} {
		if err := cfg.send(t.Context(), &c, 0, &b); err != nil {
			t.Fatal(err)
		}
		w := cfg.summarize(&b, snapshot{}, snapshot{})
		if w.Missed != 3 || w.Verified != 0 || *w.Tail != (tailStats{MissedBusy: want}) {
			t.Fatalf("unexpected skipped slots %+v", w)
		}
		b.start = b.start.Add(time.Second / 2)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cfg.send(ctx, &c, 0, &b); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled worker returned %v", err)
	}
}

func TestTailReplay(t *testing.T) {
	var stats tailStats
	stats.record(1500, 1800, 300)
	stats.record(500, 1800, 300)
	stats.record(0, 1000, 1000)
	stats.record(500, 1000, 1700)
	if stats != (tailStats{Busy: 1, Dispatch: 1, RTT: 2}) {
		t.Fatal(stats)
	}
	path := filepath.Join(t.TempDir(), "pacing.json")
	r := report{Config: config{Workers: 1, Rate: 1, Windows: 1, Lead: time.Millisecond},
		Warmup:  window{Tail: &tailStats{Busy: 5}, ClientCPUUS: 100},
		Windows: []window{{Verified: 4, Missed: 1, Tail: &stats, ClientCPUUS: 7500000}}}
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := replay(path, &out); err != nil || !strings.Contains(out.String(), "worker busy 1, dispatch 1, RTT 2") ||
		!strings.Contains(out.String(), "Generator CPU 1.500") || !strings.Contains(out.String(), "≥2 ms or missed 5 of 5 scheduled (100.000%)") {
		t.Fatalf("%v %s", err, out.String())
	}
	for _, invalid := range []*tailStats{nil, {RTT: 5}, {Dispatch: -1}, {MissedBusy: 2}} {
		r.Windows[0].Tail = invalid
		if err := save(path, r); err != nil {
			t.Fatal(err)
		}
		if replay(path, &out) == nil {
			t.Fatalf("accepted invalid tail %+v", invalid)
		}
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

func TestSchedulerSummary(t *testing.T) {
	r := report{Procs: 2, Windows: []window{{Verified: 998, Missed: 2, BoundarySlots: 20, BoundaryMissed: 1, AnalysisUS: 4560}}}
	var out strings.Builder
	r.summary(&out)
	if strings.Contains(out.String(), "GOMAXPROCS") {
		t.Fatal("legacy reports have no scheduler samples")
	}
	out.Reset()
	r.ServerProcs = 1
	r.Windows[0].ServerScheduler.AtLeast1ms = 7
	r.Windows[0].ClientScheduler.AtLeast1ms = 3
	r.summary(&out)
	for _, want := range []string{"2 client / 1 server", "3 client / 7 server", "missed 1 of 20", "4.56 ms"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}
