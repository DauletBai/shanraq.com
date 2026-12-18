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
	for _, s := range series {
		if s.Schema != 1 || s.Suite != "cross-http" || s.Smoke || !s.Preflight || s.Rounds != 5 || len(s.Cases) != 40 || len(s.Power) != 81 || len(s.Digest) != 64 || s.Digest != series[0].Digest {
			t.Fatal("invalid series or build mismatch")
		}
		for _, state := range s.Power {
			if !strings.Contains(state, "'AC Power'") || !strings.HasSuffix(state, "lowpowermode=0") {
				t.Fatal("inconsistent power")
			}
		}
		type scenario struct {
			profile       string
			clients, warm int
		}
		seen := map[scenario]map[string]bool{}
		for _, c := range s.Cases {
			key := scenario{c.Profile, c.Clients, c.Warmup}
			if seen[key] == nil {
				seen[key] = map[string]bool{}
			}
			if seen[key][c.Adapter] || !slices.Contains([]string{"hyper", "actix", "laravel", "shanraq", "axum"}, c.Adapter) ||
				(c.Warmup != 0 && c.Warmup != 64) || (c.Clients != 1 && c.Clients != 16) || len(c.Runs) != 5 ||
				c.Count != map[string]int{"json": 512, "payment": 128}[c.Profile] || c.Count == 0 {
				t.Fatal("unexpected case", key)
			}
			seen[key][c.Adapter] = true
			for round, r := range c.Runs {
				values := slices.Sorted(slices.Values(r.Samples))
				n := c.Count
				if r.Errors != 0 || len(values) != n || values[0] <= 0 || r.Peak <= 0 || r.Startup <= 0 || r.Elapsed <= 0 ||
					r.Position != (len(seen[key])-1-round+5)%5 ||
					r.P50 != float64(values[(50*n-1)/100]) || r.P95 != float64(values[(95*n-1)/100]) || r.P99 != float64(values[(99*n-1)/100]) ||
					float64(values[n-1]) > r.Elapsed || math.Abs(r.Rate-float64(n)*1e9/r.Elapsed) > 1e-6 ||
					(c.Profile == "payment" && r.Checked != n+c.Warmup) {
					t.Fatal("inconsistent round", key, c.Adapter, round)
				}
			}
		}
	}
	panels := crossPanels()
	if len(panels) != 8 {
		t.Fatal("missing comparison")
	}
	for _, p := range panels {
		if len(p.Rows) != 5 {
			t.Fatal("incomplete comparison")
		}
		for i, r := range p.Rows {
			if r.Version == "" || r.Name == "" || i > 0 && r.median > p.Rows[i-1].median {
				t.Fatal("mislabelled or unsorted rows")
			}
		}
	}
	w := httptest.NewRecorder()
	benchmarkSite(t.Context()).ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	if w.Code != 200 || strings.Count(w.Body.String(), `data-label="Rate/s"`) != 40 ||
		!strings.Contains(w.Body.String(), `href="/static/rust-cross.json"`) {
		t.Fatal("missing cross results or source")
	}
}
