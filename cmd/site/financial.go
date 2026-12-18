package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
)

type financialRun struct {
	Rate    float64 `json:"ops_s"`
	P95     float64 `json:"p95_ns"`
	P99     float64 `json:"p99_ns"`
	Peak    float64 `json:"peak_rss_bytes"`
	Elapsed float64 `json:"elapsed_ns"`
	Errors  int
}

type financialSeries struct {
	Schema, Rounds, Workers int
	Smoke                   bool
	Power                   []string
	Revision                string `json:"source_sha256"`
	Cases                   []struct {
		Name, Mode    string
		Count, Warmup int
		Runs          []financialRun
	}
}

type financialRow struct {
	Label, Unit, Median, Range, P95, P99, Peak string
}

type financialPanel struct {
	Mode string
	Rows []financialRow
}

func midpoint(sorted []float64) float64 {
	n := len(sorted)
	return (sorted[(n-1)/2] + sorted[n/2]) / 2
}

func rateText(rate float64) string {
	s := strconv.FormatFloat(rate, 'f', 0, 64)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func latencyText(ns float64) string {
	if ns >= 1e6 {
		return fmt.Sprintf("%.2f ms", ns/1e6)
	}
	if ns >= 1e3 {
		return fmt.Sprintf("%.2f µs", ns/1e3)
	}
	return fmt.Sprintf("%.0f ns", ns)
}

// Aggregate individual rounds. Each series gets one vote per round, even
// when the two series have different lengths.
var financialPanels = sync.OnceValue(func() []financialPanel {
	raw, err := publicFiles.ReadFile("static/rust-financial.json")
	if err != nil {
		panic(err)
	}
	var reports []financialSeries
	if err := json.Unmarshal(raw, &reports); err != nil {
		panic(err)
	}
	tests := []struct{ name, label, unit string }{
		{"ledger", "Ledger", "Direct posting"},
		{"rtgs", "RTGS", "Funded payment"},
		{"queue", "Queue cycle", "Two postings"},
		{"retry", "Retry", "Receipt lookup"},
		{"mirror", "Mirrored RTGS", "Synced payment"},
		{"reopen", "Reopen", "128 commands"},
		{"failover", "Local failover", "Two new copies"},
	}
	panels := []financialPanel{{Mode: "Warm"}, {Mode: "Cold"}}
	for k, mode := range []string{"warm", "cold"} {
		for _, test := range tests {
			var rates, p95, p99, rss []float64
			for _, report := range reports {
				for _, c := range report.Cases {
					if c.Name != test.name || c.Mode != mode {
						continue
					}
					for _, r := range c.Runs {
						rates = append(rates, r.Rate)
						p95 = append(p95, r.P95)
						p99 = append(p99, r.P99)
						rss = append(rss, r.Peak)
					}
				}
			}
			for _, s := range [][]float64{rates, p95, p99, rss} {
				slices.Sort(s)
			}
			panels[k].Rows = append(panels[k].Rows, financialRow{test.label, test.unit, rateText(midpoint(rates)), rateText(rates[0]) + " – " + rateText(rates[len(rates)-1]), latencyText(midpoint(p95)), latencyText(midpoint(p99)), fmt.Sprintf("%.1f", midpoint(rss)/(1<<20))})
		}
	}
	return panels
})
