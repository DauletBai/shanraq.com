package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
)

type financialRun struct {
	Rate      float64 `json:"ops_s"`
	P95       float64 `json:"p95_ns"`
	P99       float64 `json:"p99_ns"`
	Peak      float64 `json:"peak_rss_bytes"`
	Elapsed   float64 `json:"elapsed_ns"`
	Repair    float64 `json:"repair_ns"`
	Campaign  float64 `json:"campaign_ns"`
	Samples   []int64 `json:"samples_ns"`
	Exchanges int     `json:"exchanges_per_voter"`
	Errors    int
}

type financialSeries struct {
	Schema, Rounds, Workers, Voters, Gap, Depth int
	Bursts                                      []int
	MixedBursts                                 []int `json:"mixed_bursts"`
	Suite                                       string
	Smoke                                       bool
	Power                                       []string
	Revision                                    string `json:"source_sha256"`
	Cases                                       []struct {
		Name, Mode                       string
		Count, Warmup, Width, Cap, Depth int
		RepairWrites                     int `json:"repair_writes"`
		Runs                             []financialRun
	}
}

type financialRow struct {
	Label, Unit, Median, Range, P95, P99, Peak, Repair string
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

type financialTable struct {
	ID      string
	Grouped bool
	Panels  []financialPanel
}

type financialCase struct{ name, label, unit string }

var financialPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-financial.json", []financialCase{
		{"ledger", "Ledger", "Direct posting"},
		{"rtgs", "RTGS", "Funded payment"},
		{"queue", "Queue cycle", "Two postings"},
		{"retry", "Retry", "Receipt lookup"},
		{"mirror", "Mirrored RTGS", "Synced payment"},
		{"reopen", "Reopen", "128 commands"},
		{"failover", "Local failover", "Two new copies"},
	})
})

var groupPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-groups.json", []financialCase{
		{"group-1", "1 payment", "Control"},
		{"group-8", "8 payments", "64 groups"},
		{"group-32", "32 payments", "16 groups"},
		{"group-128", "128 payments", "4 groups"},
	})
})

var clusterPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-cluster.json", []financialCase{
		{"fresh", "Fresh TLS", "One exchange"},
		{"reuse", "Reused TLS", "Up to 256 exchanges"},
	})
})

var parallelPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-parallel.json", []financialCase{
		{"reuse", "Sequential", "1 payment"},
		{"parallel-1", "Parallel", "1 payment"},
		{"parallel-8", "Parallel", "8 payments"},
		{"serial-32", "Sequential", "32 payments"},
		{"parallel-32", "Parallel", "32 payments"},
	})
})

var pipelinePanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-pipeline.json", []financialCase{
		{"barrier-32", "Wait per batch", "32 payments"},
		{"pipe-32", "Pipeline", "32 payments"},
		{"barrier-64", "Wait per batch", "64 payments"},
		{"pipe-64", "Pipeline", "64 payments"},
		{"adaptive", "Pipeline", "Adaptive"},
		{"mixed-32", "Mixed arrivals", "Pipeline · limit 32"},
		{"mixed-adaptive", "Mixed arrivals", "Pipeline · adaptive"},
	})
})

var ioPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-io.json", []financialCase{
		{"barrier-32", "Wait per batch", "32 payments"},
		{"pipe-32", "Pipeline", "32 payments"},
		{"paced-32", "Paced", "32 payments"},
		{"barrier-64", "Wait per batch", "64 payments"},
		{"pipe-64", "Pipeline", "64 payments"},
		{"paced-64", "Paced", "64 payments"},
		{"barrier-128", "Wait per batch", "128 payments"},
		{"paced-128", "Paced", "128 payments"},
	})
})

// Pool individual rounds across series before computing medians.
func summarizeFinancial(path string, tests []financialCase) []financialPanel {
	raw, err := publicFiles.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var reports []financialSeries
	if err := json.Unmarshal(raw, &reports); err != nil {
		panic(err)
	}
	panels := []financialPanel{{Mode: "Warm"}, {Mode: "Cold"}}
	for k, mode := range []string{"warm", "cold"} {
		for _, test := range tests {
			var rates, p95, p99, rss, repairs []float64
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
						repairs = append(repairs, r.Repair)
					}
				}
			}
			for _, s := range [][]float64{rates, p95, p99, rss, repairs} {
				slices.Sort(s)
			}
			panels[k].Rows = append(panels[k].Rows, financialRow{test.label, test.unit, rateText(midpoint(rates)), rateText(rates[0]) + " – " + rateText(rates[len(rates)-1]), latencyText(midpoint(p95)), latencyText(midpoint(p99)), fmt.Sprintf("%.1f", midpoint(rss)/(1<<20)), latencyText(midpoint(repairs))})
		}
	}
	return panels
}
