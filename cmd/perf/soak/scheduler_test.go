package main

import (
	"strings"
	"testing"
	"time"
)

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
