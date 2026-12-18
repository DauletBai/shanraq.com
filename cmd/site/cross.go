package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
)

type crossSeries struct {
	Started          string `json:"started_utc"`
	Schema, Rounds   int
	Smoke, Preflight bool
	Suite            string
	Power, Adapters  []string
	Versions         map[string]string
	Digest           string `json:"source_sha256"`
	Cases            []struct {
		Profile, Adapter, Mode string
		Clients, Warmup, Count int
		Runs                   []struct {
			financialRun
			Position, Connections int
			Startup               float64 `json:"startup_ns"`
		}
	}
}

type crossPanel struct {
	Profile, Mode, Connection string
	Clients                   int
	Rows                      []crossRow
}

type crossScore struct {
	Name   string
	Counts [6]int
}

// Each panel is one workload, connection policy and start mode.
// A tie credits every matching adapter. Never sum heterogeneous metrics.
var crossScores = sync.OnceValue(func() []crossScore {
	scores := make(map[string][6]int)
	for _, panel := range crossPanels() {
		for _, r := range panel.Rows {
			counts := scores[r.Name]
			for i, first := range r.Best {
				if first {
					counts[i]++
				}
			}
			scores[r.Name] = counts
		}
	}
	var rows []crossScore
	for _, name := range slices.Sorted(maps.Keys(scores)) {
		rows = append(rows, crossScore{name, scores[name]})
	}
	return rows
})

type crossRow struct {
	values                                                   [6]float64
	Best                                                     [6]bool
	Name, Version, Rate, Range, P50, P95, P99, Peak, Startup string
	median                                                   float64
}

func crossReports() []crossSeries {
	raw, err := publicFiles.ReadFile("static/rust-cross.json")
	if err != nil {
		panic(err)
	}
	var series []crossSeries
	if err := json.Unmarshal(raw, &series); err != nil {
		panic(err)
	}
	return series
}

var crossPanels = sync.OnceValue(func() []crossPanel {
	series := crossReports()
	s := series[0]
	// The repeat mirrors the adapter order. Join by workload, never by position.
	type key struct {
		profile, adapter, mode string
		clients, warmup, count int
	}
	index := make(map[key]int)
	for i, c := range s.Cases {
		index[key{c.Profile, c.Adapter, c.Mode, c.Clients, c.Warmup, c.Count}] = i
	}
	for _, other := range series[1:] {
		if other.Digest != s.Digest || !maps.Equal(other.Versions, s.Versions) || len(other.Cases) != len(index) {
			panic("unmatched benchmark series")
		}
		remaining := maps.Clone(index)
		for _, c := range other.Cases {
			k := key{c.Profile, c.Adapter, c.Mode, c.Clients, c.Warmup, c.Count}
			i, ok := remaining[k]
			if !ok {
				panic("unmatched benchmark case")
			}
			delete(remaining, k)
			s.Cases[i].Runs = append(s.Cases[i].Runs, c.Runs...)
		}
	}
	names := map[string][2]string{
		"native": {"Shanraq Native", "shanraq-http"}, "shanraq": {"Shanraq Hyper", "shanraq-http"}, "hyper": {"Hyper", "hyper"},
		"laravel": {"Laravel Rust", "laravel-rust"}, "actix": {"Actix Web", "actix-web"}, "axum": {"Axum", "axum"},
	}
	var panels []crossPanel
	for _, profile := range []string{"json", "payment"} {
		for _, session := range []struct {
			clients    int
			connection string
		}{{128, "keep"}, {64, "keep"}, {16, "keep"}, {1, "keep"}, {16, "close"}} {
			for _, mode := range []string{"warm", "cold"} {
				panel := crossPanel{Profile: profile, Mode: mode, Clients: session.clients, Connection: session.connection}
				for _, c := range s.Cases {
					if c.Profile != profile || c.Clients != session.clients || c.Mode != session.connection || (c.Warmup == 0) != (mode == "cold") {
						continue
					}
					var rates, p50, p95, p99, peak, start []float64
					for _, r := range c.Runs {
						rates = append(rates, r.Rate)
						p50 = append(p50, r.P50)
						p95 = append(p95, r.P95)
						p99 = append(p99, r.P99)
						peak = append(peak, r.Peak)
						start = append(start, r.Startup)
					}
					for _, v := range [][]float64{rates, p50, p95, p99, peak, start} {
						slices.Sort(v)
					}
					label := names[c.Adapter]
					panel.Rows = append(panel.Rows, crossRow{
						Name: label[0], Version: s.Versions[label[1]], Rate: rateText(midpoint(rates)),
						Range: rateText(rates[0]) + " – " + rateText(rates[len(rates)-1]),
						P50:   latencyText(midpoint(p50)), P95: latencyText(midpoint(p95)), P99: latencyText(midpoint(p99)),
						Peak: fmt.Sprintf("%.1f", midpoint(peak)/(1<<20)), Startup: latencyText(midpoint(start)),
						median: midpoint(rates),
						values: [6]float64{midpoint(rates), midpoint(p50), midpoint(p95), midpoint(p99), midpoint(peak), midpoint(start)},
					})
				}
				// Compare unrounded medians. Rate is the only higher-is-better metric.
				for col := range panel.Rows[0].values {
					best := panel.Rows[0].values[col]
					for _, r := range panel.Rows[1:] {
						if col == 0 {
							best = max(best, r.values[col])
						} else {
							best = min(best, r.values[col])
						}
					}
					for i := range panel.Rows {
						panel.Rows[i].Best[col] = panel.Rows[i].values[col] == best
					}
				}
				slices.SortFunc(panel.Rows, func(a, b crossRow) int {
					if a.median > b.median {
						return -1
					}
					if a.median < b.median {
						return 1
					}
					return 0
				})
				panels = append(panels, panel)
			}
		}
	}
	return panels
})

// Compare the two Native builds within each round. The separate six-adapter
// comparison has a different order and workload and must not enter these medians.
type deliveryReport struct {
	Before, After, Units, CPU, Power string
	Source                           string `json:"candidate_source"`
	Cases                            []deliveryCase
}

type deliveryCase struct {
	Profile                string
	Clients, Warmup, Count int
	Rounds                 []struct {
		Before, After struct{ Elapsed, P99 int64 }
	}
}

type deliveryRow struct {
	Workload, Before, After, Change, OldTail, NewTail string
	Wins                                              int
}

func readDeliveryReport() deliveryReport {
	return readPair("static/rust-delivery.json")
}

func readPair(path string) deliveryReport {
	data, err := publicFiles.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var report deliveryReport
	if err := json.Unmarshal(data, &report); err != nil {
		panic(err)
	}
	return report
}

var deliveryRows = sync.OnceValue(func() []deliveryRow { return pairedRows(readDeliveryReport()) })
var hyperHistory = sync.OnceValue(func() []deliveryRow { return pairedRows(readPair("static/rust-hyper-history.json")) })
var writerRows = sync.OnceValue(func() []deliveryRow { return pairedRows(readPair("static/rust-writer.json")) })

func pairedRows(report deliveryReport) []deliveryRow {
	var rows []deliveryRow
	for _, c := range report.Cases {
		start := "cold"
		if c.Warmup != 0 {
			start = "warm"
		}
		r := deliveryRow{Workload: fmt.Sprintf("%s · %d · %s", c.Profile, c.Clients, start)}
		if c.Count == 960 {
			r.Workload += " · long"
		}
		var oldRate, newRate, oldTail, newTail []float64
		for _, pair := range c.Rounds {
			if pair.Before.Elapsed > pair.After.Elapsed {
				r.Wins++
			}
			oldRate = append(oldRate, float64(c.Count)*1e9/float64(pair.Before.Elapsed))
			newRate = append(newRate, float64(c.Count)*1e9/float64(pair.After.Elapsed))
			oldTail = append(oldTail, float64(pair.Before.P99))
			newTail = append(newTail, float64(pair.After.P99))
		}
		for _, v := range [][]float64{oldRate, newRate, oldTail, newTail} {
			slices.Sort(v)
		}
		before, after := midpoint(oldRate), midpoint(newRate)
		r.Before, r.After = rateText(before), rateText(after)
		r.Change = fmt.Sprintf("%+.2f%%", 100*(after/before-1))
		r.OldTail, r.NewTail = latencyText(midpoint(oldTail)), latencyText(midpoint(newTail))
		rows = append(rows, r)
	}
	return rows
}
