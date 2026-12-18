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
		if s.Schema != 1 || s.Suite != "cross-http-sessions" || s.Smoke || !s.Preflight || s.Rounds != 6 || len(s.Cases) != 120 || len(s.Power) != 241 || len(s.Digest) != 64 || s.Digest != series[0].Digest {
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
			count := map[int]int{1: 1024, 16: 512, 64: 4096, 128: 4096}[c.Clients]
			if c.Profile == "payment" {
				count = map[int]int{1: 128, 16: 128, 64: 256, 128: 896}[c.Clients]
			}
			connections := c.Clients
			if c.Mode == "close" && c.Clients == 16 {
				connections = c.Count + c.Warmup
			} else if c.Mode != "keep" {
				t.Fatal("unexpected session", key)
			}
			if seen[key][c.Adapter] || !slices.Contains(adapters, c.Adapter) ||
				(c.Warmup != 0 && c.Warmup != max(64, c.Clients)) || (c.Profile != "json" && c.Profile != "payment") || len(c.Runs) != 6 ||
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
	if len(panels) != 20 {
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
			for col, value := range r.values {
				best := true
				for _, other := range p.Rows {
					if col == 0 && other.values[col] > value || col > 0 && other.values[col] < value {
						best = false
					}
				}
				if best != r.Best[col] {
					t.Errorf("wrong leader for %s metric %d", r.Name, col)
				}
			}
			seen[r.Name] = true
			if r.Version == "" || r.Name == "" || i > 0 && r.median > p.Rows[i-1].median {
				t.Fatal("mislabelled or unsorted rows")
			}
		}
	}
	w := httptest.NewRecorder()
	benchmarkSite(t.Context()).ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	if w.Code != 200 || strings.Count(w.Body.String(), `data-label="Rate/s"`) != 120 ||
		!strings.Contains(w.Body.String(), `id="cross-128"`) ||
		!strings.Contains(w.Body.String(), `First places by metric`) ||
		strings.Count(w.Body.String(), `title="Best median"`) < 120 ||
		!strings.Contains(w.Body.String(), "Battery power · Low Power Mode off") ||
		!strings.Contains(w.Body.String(), `href="/static/rust-cross.json"`) {
		t.Fatal("missing cross results or source")
	}
}

func TestNativeDelivery(t *testing.T) {
	report := readDeliveryReport()
	current := crossReports()[0]
	if report.Before != "XXXIII" || report.After != "XXXIV" || report.Units != "ns" || report.CPU != "Apple M2" ||
		report.Source != "d489fb76ef8b34f5aecc1f472bc900aae7d8cce08b9fe4cb7c41b27b7f1d7c25" || report.Power != current.Power[0] || len(report.Cases) != 9 {
		t.Fatal("Native delivery series do not match the XXXIV archive")
	}
	rows := deliveryRows()
	seen := map[string]bool{}
	for i, c := range report.Cases {
		jsonCase := c.Profile == "JSON" && c.Count == 4096 && slices.Contains([]int{1, 16, 64}, c.Clients)
		payment := c.Profile == "Payments" && c.Clients == 64 && (c.Count == 256 || (c.Count == 960 && c.Warmup == 64))
		r := rows[i]
		if (!jsonCase && !payment) || (c.Warmup != 0 && c.Warmup != 64) || len(c.Rounds) != 24 || seen[r.Workload] {
			t.Fatal("unexpected paired workload", r.Workload)
		}
		seen[r.Workload] = true
		var wins int
		for _, pair := range c.Rounds {
			a, b := pair.Before, pair.After
			if a.P99 <= 0 || b.P99 <= 0 || a.Elapsed < a.P99 || b.Elapsed < b.P99 {
				t.Fatal("invalid timing", r.Workload)
			}
			if b.Elapsed < a.Elapsed {
				wins++
			}
		}
		if r.Wins != wins {
			t.Fatal("wrong win count", r.Workload)
		}
	}
}

func TestRustPaymentWriter(t *testing.T) {
	report := readPair("static/rust-writer.json")
	rows := writerRows()
	if report.Before != "XXXVII" || report.After != "XXXVIII" || report.CPU != "Apple M2" ||
		report.Units != "ns" || len(report.Source) != 64 || report.Power != crossReports()[0].Power[0] ||
		len(report.Cases) != 8 || len(rows) != 8 {
		t.Fatal("unexpected writer report")
	}
	seen := make(map[string]bool)
	for i, c := range report.Cases {
		start := c.Warmup == 0 && c.Count == 8192 || c.Warmup == 1024 && c.Count == 64512
		row := rows[i]
		if !start || (c.Profile != "Hyper" && c.Profile != "Native") || (c.Clients != 64 && c.Clients != 128) ||
			len(c.Rounds) != 4 || seen[row.Workload] {
			t.Fatal("unexpected writer workload", row.Workload)
		}
		seen[row.Workload] = true
		var wins int
		for _, pair := range c.Rounds {
			a, b := pair.Before, pair.After
			if a.P99 <= 0 || b.P99 <= 0 || a.Elapsed < a.P99 || b.Elapsed < b.P99 {
				t.Fatal("invalid writer timing", row.Workload)
			}
			if b.Elapsed < a.Elapsed {
				wins++
			}
		}
		if row.Wins != wins {
			t.Fatal("incorrect writer comparison", row.Workload)
		}
	}
	w := httptest.NewRecorder()
	benchmarkSite(t.Context()).ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	html := w.Body.String()
	for _, marker := range []string{`id="writer"`, `href="/static/rust-writer.json"`, "Shanraq Native · 128 · warm", "Shanraq Hyper · 64 · cold", "Repeated full books"} {
		if !strings.Contains(html, marker) {
			t.Errorf("missing %q", marker)
		}
	}
}

func TestDirectHyperHistory(t *testing.T) {
	report := readPair("static/rust-hyper-history.json")
	series := crossReports()
	if report.Source != series[0].Digest || report.Before != "XXXIV" || report.After != "XXXIX" ||
		report.Power != series[0].Power[0] || report.Units != "ns" || len(report.Cases) != 16 {
		t.Fatal("wrong direct Hyper series")
	}
	seen := map[string]bool{}
	for i, c := range report.Cases {
		row := hyperHistory()[i]
		if seen[row.Workload] || len(c.Rounds) != 12 {
			t.Fatal("unexpected history case", row.Workload)
		}
		seen[row.Workload] = true
		n := 0
		for _, s := range series {
			for _, current := range s.Cases {
				if current.Adapter != "hyper" || current.Clients != c.Clients || current.Count != c.Count ||
					current.Warmup != c.Warmup || strings.HasPrefix(c.Profile, "JSON") != (current.Profile == "json") ||
					strings.HasSuffix(c.Profile, "new TCP") != (current.Mode == "close") {
					continue
				}
				for _, run := range current.Runs {
					a, b := c.Rounds[n].Before, c.Rounds[n].After
					if float64(b.Elapsed) != run.Elapsed || float64(b.P99) != run.P99 || a.P99 <= 0 || a.P99 > a.Elapsed {
						t.Fatal("history mismatch", row.Workload)
					}
					n++
				}
			}
		}
		if n != 12 {
			t.Fatal("missing matching runs", row.Workload)
		}
	}
}
