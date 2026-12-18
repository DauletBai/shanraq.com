package main

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestFinancialReport(t *testing.T) {
	verifySeries(t, "static/rust-financial.json", []int{9, 5}, 14)
	verifySeries(t, "static/rust-groups.json", []int{5, 5}, 8)
	verifySeries(t, "static/rust-cluster.json", []int{5, 5}, 4)
	if groupPanels()[0].Rows[3].Median != "14,158" {
		t.Fatal("warm group result disagrees with the published summary")
	}
	if midpoint([]float64{1, 3, 5, 90}) != 4 || rateText(1234567.3) != "1,234,567" {
		t.Fatal("invalid financial summary")
	}
	h := benchmarkSite(t.Context())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/rust", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), `class="financial"`) || strings.Contains(w.Body.String(), `/static/rust-`) {
		t.Fatal("financial reports must stay off the framework overview")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	s := w.Body.String()
	if w.Code != 200 || strings.Count(s, "<td data-label=\"Median/s\">") != 26 || !strings.Contains(s, `href="/static/rust-cluster.json"`) || strings.Count(s, `data-label="Catch-up"`) != 4 || !strings.Contains(s, `href="/static/rust-financial.json"`) || !strings.Contains(s, `href="/static/rust-groups.json"`) {
		t.Fatal("missing financial results")
	}
	for _, p := range slices.Concat(financialPanels(), groupPanels(), clusterPanels()) {
		for _, row := range p.Rows {
			if !strings.Contains(s, row.Range) || !strings.Contains(s, row.P99) {
				t.Fatal(row.Label)
			}
		}
	}
}

func verifySeries(t *testing.T, path string, rounds []int, cases int) {
	t.Helper()
	raw, err := publicFiles.ReadFile(path)
	var reports []financialSeries
	if err != nil || json.Unmarshal(raw, &reports) != nil || len(reports) != 2 {
		t.Fatal("need two financial benchmark series")
	}
	cluster := path == "static/rust-cluster.json"
	for i, r := range reports {
		readings := r.Rounds + 1
		if cluster {
			readings = r.Rounds*cases + 1
			if r.Suite != "cluster" || r.Gap != 16 || r.Voters != 3 {
				t.Fatal("invalid cluster setup")
			}
		}
		if r.Rounds != rounds[i] || r.Schema != 1 || r.Smoke || r.Workers != 1 || len(r.Revision) != 64 || r.Revision != reports[0].Revision || len(r.Cases) != cases || len(r.Power) != readings {
			t.Fatal("unexpected series metadata")
		}
		for _, mode := range r.Power {
			if !strings.Contains(mode, "'AC Power'") || !strings.HasSuffix(mode, "lowpowermode=0") {
				t.Fatal("unexpected power profile")
			}
		}
		seen := map[string]bool{}
		for _, c := range r.Cases {
			name := c.Name + "/" + c.Mode
			if seen[name] || c.Count < 100 || len(c.Runs) != r.Rounds || (c.Mode == "cold") != (c.Warmup == 0) {
				t.Fatal(name)
			}
			if cluster {
				warmup, ok := map[string]int{"warm": 32, "cold": 0}[c.Mode]
				if !ok || c.Warmup != warmup || c.Count != 256 || (c.Name != "fresh" && c.Name != "reuse") {
					t.Fatal(name)
				}
			}
			if path == "static/rust-groups.json" {
				switch c.Name {
				case "group-1", "group-8", "group-32", "group-128":
				default:
					t.Fatal(name)
				}
				warmup, ok := map[string]int{"warm": 128, "cold": 0}[c.Mode]
				if !ok || c.Count != 512 || c.Warmup != warmup {
					t.Fatal(name)
				}
			}
			seen[name] = true
			for _, s := range c.Runs {
				if cluster {
					if s.Repair <= 0 || s.Campaign <= 0 || len(s.Samples) != c.Count {
						t.Fatal(name)
					}
					sorted := slices.Sorted(slices.Values(s.Samples))
					var sum int64
					for _, ns := range sorted {
						sum += ns
					}
					if sorted[0] <= 0 || float64(sum) > s.Elapsed || float64(sorted[(95*c.Count-1)/100]) != s.P95 || float64(sorted[(99*c.Count-1)/100]) != s.P99 {
						t.Fatal("inconsistent raw timings", name)
					}
				}
				if s.Errors != 0 || s.Elapsed <= 0 || s.Rate <= 0 || (!cluster && s.Peak <= 0) || s.P95 <= 0 || s.P99 < s.P95 || math.Abs(s.Rate*s.Elapsed/1e9-float64(c.Count)) > 0.0001 {
					t.Fatal(name)
				}
			}
		}
	}
}
