package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
)

type financialRun struct {
	Barrier      float64       `json:"barrier_ns"`
	Reopen       float64       `json:"reopen_ns"`
	Checked      int           `json:"checked_receipts"`
	Retry        *financialRun `json:"retry"`
	P50          float64       `json:"p50_ns"`
	Max          float64       `json:"max_ns"`
	ReopenedPeak float64       `json:"reopened_peak_rss_bytes"`
	JournalBytes int           `json:"journal_bytes"`
	Rate         float64       `json:"ops_s"`
	P95          float64       `json:"p95_ns"`
	P99          float64       `json:"p99_ns"`
	Peak         float64       `json:"peak_rss_bytes"`
	Elapsed      float64       `json:"elapsed_ns"`
	Repair       float64       `json:"repair_ns"`
	Campaign     float64       `json:"campaign_ns"`
	Samples      []int64       `json:"samples_ns"`
	Exchanges    int           `json:"exchanges_per_voter"`
	Errors       int
}

type financialSeries struct {
	Overlap  int `json:"intersecting_recovery"`
	Topology string
	Clients  int
	Drill    struct {
		Verified    int
		Next        int `json:"next_sequence"`
		Unavailable int `json:"unavailable_checks"`
	} `json:"fault_drill"`
	Schema, Rounds, Workers, Voters, Gap, Depth int
	Bursts                                      []int
	MixedBursts                                 []int `json:"mixed_bursts"`
	Suite                                       string
	Smoke                                       bool
	Power                                       []string
	Revision                                    string `json:"source_sha256"`
	Cases                                       []struct {
		Name, Mode                                string
		Serial, Quorum                            bool
		Delay                                     int `json:"delay_ms"`
		Count, Warmup, Width, Cap, Depth, Clients int
		RepairWrites                              int `json:"repair_writes"`
		Runs                                      []financialRun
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

var quorumPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-quorum-http.json", []financialCase{
		{"grouped-0", "Wait for all", "No added delay"},
		{"quorum-0", "Quorum", "No added delay"},
		{"grouped-4", "Wait for all", "Voter 2 +4 ms"},
		{"quorum-4", "Quorum", "Voter 2 +4 ms"},
	})
})

var distributedPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-distributed-http.json", []financialCase{
		{"individual-0", "Individual", "No added delay"},
		{"grouped-0", "Grouped", "No added delay"},
		{"individual-4", "Individual", "Voter 2 +4 ms"},
		{"grouped-4", "Grouped", "Voter 2 +4 ms"},
	})
})

var commitPanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-engine-commit.json", []financialCase{
		{"serial-1", "Individual", "1 client"},
		{"replicated-1", "Grouped", "1 client"},
		{"serial-4", "Individual", "4 clients"},
		{"replicated-4", "Grouped", "4 clients"},
		{"serial-16", "Individual", "16 clients"},
		{"replicated-16", "Grouped", "16 clients"},
	})
})

var enginePanels = sync.OnceValue(func() []financialPanel {
	return summarizeFinancial("static/rust-engine.json", []financialCase{
		{"memory-1", "In memory", "1 client"},
		{"memory-4", "In memory", "4 clients"},
		{"memory-16", "In memory", "16 clients"},
		{"replicated-1", "Three journals", "1 client"},
		{"replicated-4", "Three journals", "4 clients"},
		{"replicated-16", "Three journals", "16 clients"},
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
					if report.Suite == "distributed-http" || report.Suite == "quorum-http" {
						c.Mode = "cold"
						if c.Warmup > 0 {
							c.Mode = "warm"
						}
						kind := "grouped"
						if c.Quorum {
							kind = "quorum"
						} else if c.Serial {
							kind = "individual"
						}
						c.Name = kind + "-" + strconv.Itoa(c.Delay)
					}
					if c.Name != test.name || c.Mode != mode {
						continue
					}
					for _, r := range c.Runs {
						rates = append(rates, r.Rate)
						p95 = append(p95, r.P95)
						p99 = append(p99, r.P99)
						rss = append(rss, r.Peak)
						if report.Suite == "quorum-http" {
							repairs = append(repairs, r.Barrier)
						} else if report.Suite == "distributed-http" {
							repairs = append(repairs, r.Reopen)
						} else {
							repairs = append(repairs, r.Repair)
						}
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

type restartSample struct {
	Time    float64 `json:"reopen_ns"`
	Added   int     `json:"added_bytes"`
	Checked int
}

type restartRun struct {
	Full, Local, Image, Tail restartSample
	Export                   float64  `json:"export_1024_ns"`
	Input                    []string `json:"input_sha256"`
}

type restartSeries struct {
	Schema, Rounds, Postings, Suffix int
	Suite                            string
	Smoke                            bool
	Revision                         string `json:"source_sha256"`
	Runs                             []restartRun
}

type restartRow struct{ Method, Median, Range, Added string }
type restartReport struct {
	Rows   []restartRow
	Export string
}

var restartResults = sync.OnceValue(func() restartReport {
	raw, err := publicFiles.ReadFile("static/rust-engine-recovery.json")
	if err != nil {
		panic(err)
	}
	var series []restartSeries
	if err := json.Unmarshal(raw, &series); err != nil {
		panic(err)
	}
	var samples [4][]float64
	var added [4]int
	var exports []float64
	for _, report := range series {
		for _, run := range report.Runs {
			exports = append(exports, run.Export)
			for i, sample := range []restartSample{run.Full, run.Local, run.Image, run.Tail} {
				samples[i] = append(samples[i], sample.Time)
				added[i] = sample.Added
			}
		}
	}
	slices.Sort(exports)
	out := restartReport{Export: latencyText(midpoint(exports))}
	for i, method := range []string{"Full replay", "Automatic restart", "Latest snapshot", "Snapshot + 16 slots"} {
		times := samples[i]
		slices.Sort(times)
		out.Rows = append(out.Rows, restartRow{method, latencyText(midpoint(times)), fmt.Sprintf("%.2f – %.2f ms", times[0]/1e6, times[len(times)-1]/1e6), rateText(float64(added[i]))})
	}
	return out
})
