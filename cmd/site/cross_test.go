package main

import (
	"math"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestCrossReport(t *testing.T) {
	series := crossReports()
	if len(series) != 2 || series[0].Started == series[1].Started {
		t.Fatal("expected two distinct series")
	}
	adapters := []string{"shanraq", "hyper", "axum", "laravel", "actix", "native"}
	for i, s := range series {
		if i == 1 {
			slices.Reverse(adapters)
		}
		if !slices.Equal(s.Adapters, adapters) {
			t.Fatal("incorrect adapter rotation")
		}
		if s.Schema != 1 || s.Suite != "cross-http-sessions" || s.Smoke || !s.Preflight || s.Rounds != 6 || len(s.Cases) != 96 || len(s.Power) != 193 || len(s.Digest) != 64 || s.Digest != series[0].Digest {
			t.Fatal("invalid series or build mismatch")
		}
		for _, state := range s.Power {
			if state != series[0].Power[0] || !strings.Contains(state, "'Battery Power'") || !strings.HasSuffix(state, "lowpowermode=0") {
				t.Fatal("inconsistent power")
			}
		}
		type scenario struct {
			profile, mode string
			clients, warm int
		}
		seen := map[scenario]map[string]bool{}
		for _, c := range s.Cases {
			key := scenario{c.Profile, c.Mode, c.Clients, c.Warmup}
			if seen[key] == nil {
				seen[key] = map[string]bool{}
			}
			count := map[int]int{1: 1024, 16: 512, 64: 4096}[c.Clients]
			if c.Profile == "payment" {
				count = map[int]int{1: 128, 16: 128, 64: 256}[c.Clients]
			}
			connections := c.Clients
			if c.Mode == "close" && c.Clients == 16 {
				connections = c.Count + c.Warmup
			} else if c.Mode != "keep" {
				t.Fatal("unexpected session", key)
			}
			if seen[key][c.Adapter] || !slices.Contains(adapters, c.Adapter) ||
				(c.Warmup != 0 && c.Warmup != 64) || (c.Profile != "json" && c.Profile != "payment") || len(c.Runs) != 6 ||
				c.Count != count || count == 0 {
				t.Fatal("unexpected case", key)
			}
			seen[key][c.Adapter] = true
			for round, r := range c.Runs {
				values := slices.Sorted(slices.Values(r.Samples))
				n := c.Count
				if r.Errors != 0 || len(values) != n || values[0] <= 0 || r.Peak <= 0 || r.Startup <= 0 || r.Elapsed <= 0 ||
					r.Connections != connections || r.Position != (slices.Index(adapters, c.Adapter)-round+6)%6 ||
					r.P50 != float64(values[(50*n-1)/100]) || r.P95 != float64(values[(95*n-1)/100]) || r.P99 != float64(values[(99*n-1)/100]) ||
					float64(values[n-1]) > r.Elapsed || math.Abs(r.Rate-float64(n)*1e9/r.Elapsed) > 1e-6 ||
					(c.Profile == "payment" && r.Checked != n+c.Warmup) {
					t.Fatal("inconsistent round", key, c.Adapter, round)
				}
			}
		}
	}
	panels := crossPanels()
	if len(panels) != 16 {
		t.Fatal("missing comparison")
	}
	labels := map[string]string{"Shanraq Native": "native", "Shanraq Hyper": "shanraq", "Hyper": "hyper", "Actix Web": "actix", "Axum": "axum", "Laravel Rust": "laravel"}
	for _, p := range panels {
		if len(p.Rows) != 6 {
			t.Fatal("incomplete comparison")
		}
		seen := map[string]bool{}
		for i, r := range p.Rows {
			var rates []float64
			for _, s := range series {
				for _, c := range s.Cases {
					if c.Adapter == labels[r.Name] && c.Profile == p.Profile && c.Clients == p.Clients && c.Mode == p.Connection && (c.Warmup > 0) == (p.Mode == "warm") {
						for _, run := range c.Runs {
							rates = append(rates, run.Rate)
						}
					}
				}
			}
			slices.Sort(rates)
			if seen[r.Name] || len(rates) != 12 || r.median != (rates[5]+rates[6])/2 || r.Rate != rateText(r.median) {
				t.Fatalf("wrong merged median for %s %s %s %d %s", r.Name, p.Profile, p.Mode, p.Clients, p.Connection)
			}
			seen[r.Name] = true
			if r.Version == "" || r.Name == "" || i > 0 && r.median > p.Rows[i-1].median {
				t.Fatal("mislabelled or unsorted rows")
			}
		}
	}
	w := httptest.NewRecorder()
	benchmarkSite(t.Context()).ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	if w.Code != 200 || strings.Count(w.Body.String(), `data-label="Rate/s"`) != 96 ||
		!strings.Contains(w.Body.String(), "Battery power · Low Power Mode off") ||
		!strings.Contains(w.Body.String(), `href="/static/rust-cross.json"`) {
		t.Fatal("missing cross results or source")
	}
}
