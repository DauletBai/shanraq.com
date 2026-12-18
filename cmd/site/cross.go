package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

type crossSeries struct {
	Started          string `json:"started_utc"`
	Schema, Rounds   int
	Smoke, Preflight bool
	Suite            string
	Power            []string
	Versions         map[string]string
	Digest           string `json:"source_sha256"`
	Cases            []struct {
		Profile, Adapter       string
		Clients, Warmup, Count int
		Runs                   []struct {
			financialRun
			Position int
			Startup  float64 `json:"startup_ns"`
		}
	}
}

type crossPanel struct {
	Profile, Mode string
	Clients       int
	Rows          []crossRow
}

type crossRow struct {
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
	for _, other := range series[1:] {
		for i, c := range other.Cases {
			base := &s.Cases[i]
			if c.Adapter != base.Adapter || c.Profile != base.Profile || c.Clients != base.Clients || c.Warmup != base.Warmup || c.Count != base.Count || other.Digest != s.Digest {
				panic("unmatched benchmark series")
			}
			base.Runs = append(base.Runs, c.Runs...)
		}
	}
	names := map[string][2]string{
		"shanraq": {"Shanraq Rust", "shanraq-http"}, "hyper": {"Hyper", "hyper"},
		"laravel": {"Laravel Rust", "laravel-rust"}, "actix": {"Actix Web", "actix-web"}, "axum": {"Axum", "axum"},
	}
	var panels []crossPanel
	for _, profile := range []string{"json", "payment"} {
		for _, clients := range []int{16, 1} {
			for _, mode := range []string{"warm", "cold"} {
				panel := crossPanel{Profile: profile, Mode: mode, Clients: clients}
				for _, c := range s.Cases {
					if c.Profile != profile || c.Clients != clients || (c.Warmup == 0) != (mode == "cold") {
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
					})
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
