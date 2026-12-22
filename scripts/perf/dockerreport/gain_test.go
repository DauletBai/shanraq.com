package main

import (
	"io"
	"strings"
	"testing"
)

func TestGainThreshold(t *testing.T) {
	for _, tc := range []struct {
		a, b      float64
		higher    bool
		threshold int
		want      string
	}{
		{100, 105, true, 5, "IMPROVED"}, {100, 105.001, true, 5, "IMPROVED"},
		{100, 95, false, 5, "IMPROVED"}, {100, 94.999, false, 5, "IMPROVED"},
		{100, 110, true, 10, "IMPROVED"}, {100, 89, false, 10, "IMPROVED"},
		{100, 99.999, true, 5, "REGRESSION"}, {100, 100.001, false, 5, "REGRESSION"},
		{100, 104.999, true, 5, "STABLE"}, {100, 95.001, false, 5, "STABLE"}, {100, 350, true, 10, "IMPROVED"}, {0, 0, false, 5, "STABLE"}, {0, 1, false, 5, "REGRESSION"},
	} {
		var score gainScore
		if got := score.add(tc.a, tc.b, tc.higher, tc.threshold); got != tc.want {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
}

func TestGainShare(t *testing.T) {
	for _, tc := range []struct {
		score gainScore
		want  string
	}{
		{gainScore{}, "REJECT"},
		{gainScore{33, 0, 48}, "REJECT"}, {gainScore{34, 0, 48}, "REVIEW"},
		{gainScore{38, 0, 48}, "REVIEW"}, {gainScore{39, 0, 48}, "TARGET"},
		{gainScore{16, 0, 24}, "REJECT"}, {gainScore{17, 0, 24}, "REVIEW"},
		{gainScore{19, 0, 24}, "REVIEW"}, {gainScore{20, 0, 24}, "TARGET"},
		{gainScore{4, 0, 5}, "TARGET"}, {gainScore{4, 1, 5}, "REJECT"},
		{gainScore{7, 0, 10}, "REVIEW"}, {gainScore{7, 1, 10}, "REJECT"},
		{gainScore{61, 0, 88}, "REJECT"}, {gainScore{62, 0, 88}, "REVIEW"},
		{gainScore{70, 0, 88}, "REVIEW"}, {gainScore{71, 0, 88}, "TARGET"},
		{gainScore{87, 1, 88}, "REJECT"}, {gainScore{30, 0, 44}, "REJECT"},
		{gainScore{31, 0, 44}, "REVIEW"}, {gainScore{35, 0, 44}, "REVIEW"}, {gainScore{36, 0, 44}, "TARGET"},
	} {
		if tc.score.verdict() != tc.want {
			t.Errorf("incorrect verdict for %+v", tc)
		}
	}
}

func TestGainVeto(t *testing.T) {
	for _, s := range []suite{pair, extreme, retained} {
		data := make(map[scenario]series)
		mem := make(map[scenario][4]roundCounters)
		var k scenario
		for _, r := range routes {
			for _, n := range s.connections {
				for i, b := range s.builds {
					k = scenario{r, n, b}
					var rounds series
					var counters [4]roundCounters
					cost := float64(100 - 11*i)
					for j := range rounds {
						rounds[j] = values{float64(100 + 50*i), cost, cost, cost, 100, cost, 100, cost, cost, cost}
						counters[j] = roundCounters{memory: memoryValues{cost, cost, cost, cost, cost}, pauseNS: int64(cost)}
					}
					data[k], mem[k] = rounds, counters
				}
			}
		}
		if err := s.checkGain(io.Discard, data, mem, 10); err != nil {
			t.Fatal(err)
		}
		v, c := data[k], mem[k]
		// A more frequent GC alone cannot veto a faster, cheaper server.
		for j := range c {
			c[j].memory[2] = 150
		}
		mem[k] = c
		var report strings.Builder
		if err := s.checkGain(&report, data, mem, 5); err != nil ||
			!strings.Contains(report.String(), "REGRESSION diagnostic") ||
			!strings.Contains(report.String(), "decision: TARGET") ||
			strings.Count(report.String(), " primary\n") != 6*len(routes)*len(s.connections) {
			t.Fatalf("diagnostic changed verdict: %v\n%s", err, report.String())
		}
		for j := range c {
			c[j].memory[2] = 89
		}
		for j := range v {
			switch {
			case s.postGC:
				c[j].memory[4] = 101
			case s.extremeTail():
				v[j][9] = 110
			default:
				v[j][7] = 101
			}
		}
		data[k], mem[k] = v, c
		var out strings.Builder
		if err := s.checkGain(&out, data, mem, 5); err == nil || strings.Count(out.String(), "REGRESSION") != 1 {
			t.Fatalf("expected one veto: %v\n%s", err, out.String())
		}
		c[3].pauseNS = -1
		mem[k] = c
		if err := s.checkGain(io.Discard, data, mem, 5); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatal(err)
		}
	}
}

func TestTailRoundOrderAndMissingCounters(t *testing.T) {
	var timings series
	var counters [4]roundCounters
	timings[2][3], timings[2][7] = 1250, 8200
	counters[2] = roundCounters{serverThrottleUS: 104, clientThrottleUS: -1, pauseNS: 12345}
	counters[3].pauseNS = -1
	var b strings.Builder
	printTailRounds(&b, "candidate", timings, counters)
	rows := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(rows) != 4 || rows[2] != "| candidate | 3 | 1.250 | 8.200 | 104 | — | 12.345 |" || !strings.HasSuffix(rows[3], "| — |") {
		t.Fatal(b.String())
	}
}

func TestProductionRoles(t *testing.T) {
	for _, tc := range []struct {
		s            suite
		metric, role string
	}{
		{pair, "p99.9_us", "primary"}, {tail, "p99.9_us", "primary"},
		{low, "p99.9_us", "diagnostic"}, {fresh, "p99.9_us", "diagnostic"},
		{extreme, "p99.99_us", "guard"}, {retained, "live_MiB", "guard"},
		{pair, "p50_us", "diagnostic"}, {pair, "allocs/req", "diagnostic"},
		{pair, "cpu_us/req", "primary"}, {pair, "rss_MiB", "primary"},
	} {
		if got := tc.s.metricRole(tc.metric); got != tc.role {
			t.Errorf("%s requests, %s: got %s, want %s", tc.s.requests, tc.metric, got, tc.role)
		}
	}
}
