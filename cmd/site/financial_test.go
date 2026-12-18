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
	verifySeries(t, "static/rust-parallel.json", []int{5, 5}, 10)
	verifySeries(t, "static/rust-pipeline.json", []int{5, 5}, 14)
	verifySeries(t, "static/rust-io.json", []int{5, 5}, 16)
	if ioPanels()[0].Rows[2].Median != "4,888" || ioPanels()[0].Rows[7].Median != "18,542" {
		t.Fatal("warm results disagree with the consensus I/O summary")
	}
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
	if w.Code != 200 || strings.Count(s, `data-label="Median/s"`) != 66 || strings.Count(s, `data-label="Catch-up"`) != 44 {
		t.Fatal("missing financial results")
	}
	for _, report := range []string{"financial", "groups", "cluster", "parallel", "pipeline", "io"} {
		if !strings.Contains(s, `href="/static/rust-`+report+`.json"`) {
			t.Fatal("missing report download", report)
		}
	}
	for _, p := range slices.Concat(financialPanels(), groupPanels(), clusterPanels(), parallelPanels(), pipelinePanels(), ioPanels()) {
		for _, row := range p.Rows {
			if !strings.Contains(s, `data-label="Median/s">`+row.Median+`</td>`) || !strings.Contains(s, row.Range) || !strings.Contains(s, row.P99) {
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
	parallel := path == "static/rust-parallel.json"
	pipeline := path == "static/rust-pipeline.json"
	ioSuite := path == "static/rust-io.json"
	cluster := ioSuite || pipeline || parallel || path == "static/rust-cluster.json"
	suite, powerSource := "cluster", "'AC Power'"
	if ioSuite {
		suite, powerSource = "io", "'Battery Power'"
	} else if pipeline {
		suite, powerSource = "pipeline", "'Battery Power'"
	} else if parallel {
		suite, powerSource = "parallel", "'Battery Power'"
	}
	widths := map[string]int{"reuse": 1, "parallel-1": 1, "parallel-8": 8, "serial-32": 32, "parallel-32": 32}
	for i, r := range reports {
		if ioSuite && (r.Depth != 4 || !slices.Equal(r.Bursts, []int{128}) || len(r.MixedBursts) != 0) {
			t.Fatal("unexpected I/O configuration")
		}
		if pipeline && (r.Depth != 4 || !slices.Equal(r.Bursts, []int{128}) || !slices.Equal(r.MixedBursts, []int{1, 15, 32, 80})) {
			t.Fatal("unexpected pipeline configuration")
		}
		readings := r.Rounds + 1
		if cluster {
			readings = r.Rounds*cases + 1
			if r.Suite != suite || r.Gap != 16 || r.Voters != 3 {
				t.Fatal("invalid cluster setup")
			}
		}
		if r.Rounds != rounds[i] || r.Schema != 1 || r.Smoke || r.Workers != 1 || len(r.Revision) != 64 || r.Revision != reports[0].Revision || len(r.Cases) != cases || len(r.Power) != readings {
			t.Fatal("unexpected series metadata")
		}
		for _, mode := range r.Power {
			if !strings.Contains(mode, powerSource) || !strings.HasSuffix(mode, "lowpowermode=0") {
				t.Fatal("unexpected power profile")
			}
		}
		seen := map[string]bool{}
		for _, c := range r.Cases {
			name := c.Name + "/" + c.Mode
			if seen[name] || c.Count < 100 || len(c.Runs) != r.Rounds || (c.Mode == "cold") != (c.Warmup == 0) {
				t.Fatal(name)
			}
			samples := c.Count
			exchanges := 0
			if pipeline || ioSuite {
				warmup, ok := map[string]int{"warm": 256, "cold": 0}[c.Mode]
				if ioSuite {
					kind, size, _ := strings.Cut(c.Name, "-")
					limit := map[string]int{"32": 32, "64": 64, "128": 128}[size]
					depth, writes := 1, 16
					switch kind {
					case "barrier":
					case "paced":
						writes = 1
					case "pipe":
						depth = 4
						if limit == 128 {
							t.Fatal(name)
						}
					default:
						t.Fatal(name)
					}
					if limit == 0 || c.Cap != limit || c.Depth != depth || c.RepairWrites != writes {
						t.Fatal(name)
					}
					exchanges = 4096 / limit
				} else {
					exchanges = map[string]int{"barrier-32": 128, "pipe-32": 128, "barrier-64": 64, "pipe-64": 64, "adaptive": 64, "mixed-32": 192, "mixed-adaptive": 160}[c.Name]
				}
				if !ok || c.Count != 4096 || c.Width != 128 || c.Warmup != warmup || exchanges == 0 {
					t.Fatal(name)
				}
				if c.Name == "adaptive" && c.Mode == "cold" {
					// The first two windows use limits of 16 and 32 before reaching 64.
					exchanges += 8
				}
				samples /= c.Width
			} else if cluster {
				warmup, ok := map[string]int{"warm": 32, "cold": 0}[c.Mode]
				if !ok || c.Warmup != warmup {
					t.Fatal(name)
				}
				if parallel {
					if c.Count != 1024 || c.Width <= 0 || widths[c.Name] != c.Width {
						t.Fatal(name)
					}
					samples /= c.Width
				} else if c.Count != 256 || (c.Name != "fresh" && c.Name != "reuse") {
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
					if (pipeline || ioSuite) && s.Exchanges != exchanges {
						t.Fatal("unexpected exchange count", name)
					}
					if s.Repair <= 0 || s.Campaign <= 0 || len(s.Samples) != samples {
						t.Fatal(name)
					}
					sorted := slices.Sorted(slices.Values(s.Samples))
					var sum int64
					for _, ns := range sorted {
						sum += ns
					}
					if sorted[0] <= 0 || float64(sum) > s.Elapsed || float64(sorted[(95*samples-1)/100]) != s.P95 || float64(sorted[(99*samples-1)/100]) != s.P99 {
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
