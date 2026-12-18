package main

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"slices"
	"strconv"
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
	if r := enginePanels()[0].Rows; r[3].Median != "117" || r[3].P99 != "11.19 ms" || r[5].Median != "124" || r[5].P99 != "145.35 ms" || r[5].Range != "46 – 128" {
		t.Fatal("warm results disagree with the engine summary")
	}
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
	if w.Code != 200 || strings.Count(s, `data-label="Median/s"`) != 106 || strings.Count(s, `data-label="Full run"`) != 8 || strings.Count(s, `data-label="Catch-up"`) != 44 {
		t.Fatal("missing financial results")
	}
	if !strings.Contains(s, `id="commit"`) || !strings.Contains(s, "With 16 clients in warm runs") {
		t.Fatal("missing HTTP commit comparison")
	}
	for _, report := range []string{"financial", "groups", "cluster", "parallel", "pipeline", "io", "engine", "engine-capacity", "engine-commit", "engine-commit-capacity", "engine-recovery", "distributed-http", "quorum-http"} {
		if !strings.Contains(s, `href="/static/rust-`+report+`.json"`) {
			t.Fatal("missing report download", report)
		}
	}
	for _, p := range slices.Concat(financialPanels(), groupPanels(), clusterPanels(), parallelPanels(), pipelinePanels(), ioPanels(), enginePanels(), commitPanels(), distributedPanels(), quorumPanels()) {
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

func checkEngineSamples(t *testing.T, r *financialRun, count, clients int) {
	t.Helper()
	if r == nil || len(r.Samples) != count || r.Errors != 0 || r.Elapsed <= 0 ||
		math.Abs(r.Rate*r.Elapsed/1e9-float64(count)) > 0.0001 {
		t.Fatal("missing or inconsistent engine timings")
	}
	v := slices.Clone(r.Samples)
	slices.Sort(v)
	var sum int64
	for _, ns := range v {
		sum += ns
	}
	if v[0] <= 0 || float64(sum) > float64(clients)*r.Elapsed ||
		float64(v[(50*count-1)/100]) != r.P50 || float64(v[(95*count-1)/100]) != r.P95 ||
		float64(v[(99*count-1)/100]) != r.P99 || float64(v[count-1]) != r.Max || r.Max > r.Elapsed {
		t.Fatal("engine percentiles disagree with individual samples")
	}
}

func TestEngineReports(t *testing.T) {
	checkEngineReport(t, "engine", "memory")
	checkEngineReport(t, "engine-commit", "serial")
}

func checkEngineReport(t *testing.T, name, control string) {
	t.Helper()
	raw, err := publicFiles.ReadFile("static/rust-" + name + ".json")
	var series []financialSeries
	if err != nil || json.Unmarshal(raw, &series) != nil || len(series) != 2 {
		t.Fatal("expected two complete engine series")
	}
	raw, err = publicFiles.ReadFile("static/rust-" + name + "-capacity.json")
	var full financialSeries
	if err != nil || json.Unmarshal(raw, &full) != nil {
		t.Fatal("missing capacity drill")
	}
	for i, report := range append(series, full) {
		suite, rounds, cases, count := name, 5, 12, 128
		if i == 2 {
			suite, rounds, cases, count = name+"-capacity", 1, 2, 1024
		}
		if report.Schema != 1 || report.Smoke || report.Suite != suite || report.Rounds != rounds ||
			len(report.Cases) != cases || len(report.Power) != rounds+1 || len(report.Revision) != 64 ||
			report.Revision != series[0].Revision {
			t.Fatal("invalid engine series", i)
		}
		seen := map[string]bool{}
		for _, c := range report.Cases {
			key := c.Name + "/" + c.Mode
			mode, clients, _ := strings.Cut(c.Name, "-")
			warm, ok := map[string]int{"cold": 0, "warm": 16}[c.Mode]
			if seen[key] || !ok || c.Warmup != warm || c.Count != count || len(c.Runs) != rounds ||
				(mode != control && mode != "replicated") || clients != strconv.Itoa(c.Clients) ||
				!slices.Contains([]int{1, 4, 16}, c.Clients) || (i == 2 && (c.Clients != 16 || warm != 0)) {
				t.Fatal("invalid engine case", key)
			}
			seen[key] = true
			for _, r := range c.Runs {
				if r.Checked != count+warm || r.Peak <= 0 || (mode != "memory") != (r.Reopen > 0 && r.ReopenedPeak > 0 && r.JournalBytes > 0) {
					t.Fatal("missing verification or restart data", key)
				}
				if control == "serial" && i == 2 {
					seconds := map[string]string{"serial": "8.11", "replicated": "8.42"}
					if strconv.FormatFloat(r.Reopen/1e9, 'f', 2, 64) != seconds[mode] || r.JournalBytes != 879546 {
						t.Fatal("incorrect full-book summary")
					}
				}
				if control == "serial" && r.JournalBytes != 3*(32+286*(1+count+warm)) {
					t.Fatal("expected one record per payment on each voter", key)
				}
				checkEngineSamples(t, &r, count, c.Clients)
				checkEngineSamples(t, r.Retry, count+warm, c.Clients)
			}
		}
	}
}

func TestPairedRestartReport(t *testing.T) {
	raw, err := publicFiles.ReadFile("static/rust-engine-recovery.json")
	if err != nil {
		t.Fatal(err)
	}
	var series []restartSeries
	if err := json.Unmarshal(raw, &series); err != nil || len(series) != 2 {
		t.Fatal("expected two paired series", err)
	}
	for _, report := range series {
		if report.Schema != 1 || report.Suite != "engine-recovery" || report.Smoke || report.Postings != 1024 || report.Suffix != 16 || report.Rounds != 4 || len(report.Runs) != 4 || len(report.Revision) != 64 {
			t.Fatal("unexpected restart settings")
		}
		for _, run := range report.Runs {
			if len(run.Input) != 3 || run.Export <= 0 {
				t.Fatal("missing input or export")
			}
			for _, hash := range run.Input {
				if len(hash) != 64 {
					t.Fatal("missing journal digest")
				}
			}
			for i, sample := range []restartSample{run.Full, run.Local, run.Image, run.Tail} {
				slots := []int{report.Postings, 0, 0, report.Suffix}[i]
				if sample.Checked != report.Postings || sample.Time <= 0 || sample.Added != 3*286*(1+slots) {
					t.Fatal("incorrect replay or receipt count", sample)
				}
			}
		}
	}
	w := httptest.NewRecorder()
	benchmarkSite(t.Context()).ServeHTTP(w, httptest.NewRequest("GET", "/rust/benchmarks", nil))
	for _, row := range restartResults().Rows {
		if !strings.Contains(w.Body.String(), row.Range) || !strings.Contains(w.Body.String(), row.Median) {
			t.Fatal("missing restart data", row)
		}
	}
}

func TestDistributedHTTPReport(t *testing.T) {
	for _, suite := range []string{"distributed-http", "quorum-http"} {
		t.Run(suite, func(t *testing.T) { checkDistributedReport(t, suite) })
	}
}
func checkDistributedReport(t *testing.T, suite string) {
	raw, err := publicFiles.ReadFile("static/rust-" + suite + ".json")
	var series []financialSeries
	want := 1
	if suite == "quorum-http" {
		want = 2
	}
	if err != nil || json.Unmarshal(raw, &series) != nil || len(series) != want {
		t.Fatal("missing distributed HTTP series")
	}
	for _, r := range series {
		if r.Revision != series[0].Revision {
			t.Fatal("different distributed builds")
		}
		checkDistributedSeries(t, suite, r)
	}
}
func checkDistributedSeries(t *testing.T, suite string, r financialSeries) {
	if r.Schema != 1 || r.Suite != suite || r.Topology != "loopback" || r.Clients != 16 || r.Smoke || r.Rounds != 4 || len(r.Cases) != 8 || len(r.Revision) != 64 || r.Drill.Verified != 16 || r.Drill.Next != 17 || r.Drill.Unavailable != 3 {
		t.Fatal("unexpected distributed setup or failure drill")
	}
	if len(r.Power) != 1+2*r.Rounds*len(r.Cases) {
		t.Fatal("missing power readings")
	}
	for _, p := range r.Power {
		if !strings.Contains(p, "'AC Power'") || !strings.HasSuffix(p, "lowpowermode=0") {
			t.Fatal("mixed power modes")
		}
	}
	seen := map[[3]int]bool{}
	for _, c := range r.Cases {
		key := [3]int{c.Warmup, c.Delay, 0}
		if suite == "quorum-http" && (c.Serial || r.Overlap != 8) || suite == "distributed-http" && c.Quorum {
			t.Fatal("wrong commit policy or missing recovery drill")
		}
		if c.Serial || c.Quorum {
			key[2] = 1
		}
		if seen[key] || (c.Warmup != 0 && c.Warmup != 16) || (c.Delay != 0 && c.Delay != 4) || c.Count != 64 || len(c.Runs) != r.Rounds {
			t.Fatal("mismatched test cases")
		}
		seen[key] = true
		for _, run := range c.Runs {
			values := slices.Sorted(slices.Values(run.Samples))
			if suite == "quorum-http" && run.Barrier < run.Elapsed {
				t.Fatal("missing full-run timing")
			}
			if run.Errors != 0 || run.Checked != c.Count+c.Warmup || len(values) != 64 || values[0] <= 0 ||
				run.P95 != float64(values[60]) || run.P99 != float64(values[63]) || run.P99 > run.Elapsed || run.Reopen <= 0 ||
				math.Abs(run.Rate-64e9/run.Elapsed) > 1e-6 {
				t.Fatal("inconsistent timed round", key)
			}
		}
	}
}
