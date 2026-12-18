package main

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"shanraq.com"
)

const (
	matchedM2 = "e5e59edceb3df5acbb533837de86b817bba25cc9"
	currentM2 = "3dd1c3f9d25bfba86e8f9ac85d4768164cfd0fc1"
	earlierM2 = "a6b0323cb264ce41e5a161ce3a125ec885e7b049"
	latestM2  = "13786a9e4002813e677154af1b56f695abf4f509"
)

// Archived reports ranked the standard server. Matched reports use the opposite order.
func benchmarkLabel(key string) string {
	switch key {
	case "Shanraq-Read":
		return "shanraq readhttp"
	case "Shanraq":
		return "shanraq net/http"
	}
	return key
}

func TestBenchmarkSnapshot(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	get := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	page := get("/benchmarks")
	if strings.Contains(page, `id="bench-loopback"`) || !strings.Contains(page, `id="bench-series"`) {
		t.Fatal("expected the unified ranking and a run selector")
	}
	if !strings.Contains(page, `href="/docs#http-engine"`) || !strings.Contains(page, "readhttp.Server") {
		t.Fatal("missing HTTP engine explanation")
	}
	if !strings.Contains(page, `id="bench-comparison"`) || !strings.Contains(page, "8 servers + 1 transport check") {
		t.Fatal("missing separate transport comparison")
	}
	for _, url := range []string{"/", "/go", "/rust", "/docs", "/benchmarks"} {
		if regexp.MustCompile(`Shanraq[ ·-]+(Standard|Read|Public|Automatic)\b`).MatchString(get(url)) {
			t.Errorf("%s exposes a benchmark label as a product name", url)
		}
	}
	t.Run("stream ranges", func(t *testing.T) {
		for _, pair := range [][2]int{{1, 6}, {2, 5}, {3, 4}} {
			var values []float64
			var sockets, limit, missed int
			for _, n := range pair {
				var run struct {
					Config struct{ Connections int }
					Edge   struct {
						MaxStreams int
						Profiled   bool
					}
					Windows []struct {
						Missed   int
						SmallRTT struct{ P99 float64 }
					}
				}
				raw, err := os.ReadFile(fmt.Sprintf("../../docs/benchmarks/6a091f4-streams-linux-%02d.json", n))
				if err != nil || json.Unmarshal(raw, &run) != nil || run.Edge.Profiled || len(run.Windows) != 2 {
					t.Fatalf("invalid unprofiled stream trial %d", n)
				}
				if sockets != 0 && (sockets != run.Config.Connections || limit != run.Edge.MaxStreams) {
					t.Fatal("incompatible stream trials")
				}
				sockets, limit = run.Config.Connections, run.Edge.MaxStreams
				for _, window := range run.Windows {
					missed += window.Missed
					values = append(values, window.SmallRTT.P99/1000)
				}
			}
			slices.Sort(values)
			row := fmt.Sprintf(`<th scope="row">%d</th><td>%d</td><td>%.3f</td><td>%.3f</td><td>%.3f</td><td>%d</td>`, sockets, limit, values[0], (values[1]+values[2])/2, values[3], missed)
			if !strings.Contains(page, row) {
				t.Error("missing small-response p99 range", row)
			}
		}
	})
	t.Run("linux multiplexing", func(t *testing.T) {
		if !strings.Contains(get("/go"), `href="/benchmarks#linux-http2"`) || !strings.Contains(page, `id="linux-http2"`) {
			t.Fatal("missing Linux benchmark link or target")
		}
		doc, err := os.ReadFile("../../docs/performance.md")
		if err != nil {
			t.Fatal(err)
		}
		_, section, _ := strings.Cut(string(doc), "## Stage XX HTTP/2 and multiplexing")
		section, _, _ = strings.Cut(section, "\n## ")
		rows := 0
		for line := range strings.SplitSeq(section, "\n") {
			if !strings.HasPrefix(line, "| HTTP/") {
				continue
			}
			cells := strings.Split(strings.Trim(line, "| "), " | ")
			if len(cells) != 7 || !strings.Contains(page, `<th scope="row">`+cells[0]+"</th><td>"+strings.Join(cells[1:], "</td><td>")+"</td>") {
				t.Errorf("published values disagree with %s", line)
			}
			rows++
		}
		if rows != 4 {
			t.Errorf("expected four Linux configurations, got %d", rows)
		}
	})
	for _, anchor := range []string{"performance-optimization-ii", "generated-json-benchmarks", "http-routing-and-memory", "concurrency-and-scalability", "database-and-high-load-engineering"} {
		if !strings.Contains(page, "/docs/performance.md#"+anchor) {
			t.Errorf("missing link to %s", anchor)
		}
	}
	for _, path := range []string{"/static/benchmarks.json", "/static/benchmarks.css", "/static/benchmarks.js"} {
		if !strings.Contains(page, path) || get(path) == "" {
			t.Fatal(path)
		}
	}
	for id, digest := range map[string]string{
		"m2-first": "e3570307f77ee94ec68cc7215f4b756941d6f15b2343bdbd6dabcf74a660c64a",
		"m2":       "a1e1998597b5983586951638847616a27840bc998610378759c93e7cdcaa5fc7",
	} {
		t.Run(id, func(t *testing.T) {
			if !strings.Contains(page, `href="/benchmarks?sample=`+id+`"`) {
				t.Fatal("missing report selector")
			}
			raw := []byte(get("/static/benchmarks-" + id + ".json"))
			if fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
				t.Fatal("verify the Apple M2 results in docs/performance.md before replacing this sample")
			}
			checkHTTPReport(t, raw, "", earlierM2)
		})
	}
	raw := []byte(get("/static/benchmarks.json"))
	source := os.Getenv("SHANRAQ_PUBLISH_REPORT")
	if source != "" {
		b, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != os.Getenv("SHANRAQ_PUBLISH_SHA256") {
			t.Fatal("expected the SHA-256 from the comparison job")
		}
		raw = b
	}
	checkHTTPReport(t, raw, source, "")
	t.Run("16 December archive", func(t *testing.T) {
		raw := []byte(get("/static/benchmarks-dec16.json"))
		if fmt.Sprintf("%x", sha256.Sum256(raw)) != "0a535fc2312ef7c185e7deef42ad15c9beeeb3c6a9ff9095f885dd064dacb2cc" ||
			!strings.Contains(page, `href="/benchmarks?sample=dec16"`) {
			t.Fatal("missing or modified 16 December report")
		}
	})
	t.Run("matched profiles", func(t *testing.T) {
		doc, err := os.ReadFile("../../docs/performance.md")
		if err != nil {
			t.Fatal(err)
		}
		home := strings.ReplaceAll(get("/go"), ",", "")
		if !strings.Contains(page, matchedM2) || !strings.Contains(page, `id="bench-basic"`) || !strings.Contains(page, `href="/static/benchmarks-monitored.json"`) {
			t.Fatal("missing matched profiles or source")
		}
		for _, profile := range []string{"basic", "monitored"} {
			raw := []byte(get("/static/benchmarks-" + profile + ".json"))
			r := checkHTTPReport(t, raw, "", matchedM2)
			if r.Profile != profile || r.Go != "go1.27.5" || r.CPUs != 8 || !strings.Contains(string(doc), fmt.Sprintf("%x", sha256.Sum256(raw))) {
				t.Fatal("wrong profile, environment or digest", profile)
			}
			for _, g := range r.Groups {
				if g.Server == "Shanraq" && (g.Workers == 32 || g.Workers == 128) {
					var tail, rates []float64
					for _, v := range g.Runs {
						tail = append(tail, v["p99_us"]/1000)
						rates = append(rates, v["rps"])
					}
					slices.Sort(tail)
					slices.Sort(rates)
					p99 := (tail[17] + tail[18]) / 2
					line := fmt.Sprintf("| %s | `%s` | %d | %.0f | %.3f | %.3f | %.3f |", profile, g.Route, g.Workers, (rates[17]+rates[18])/2, tail[0], p99, tail[35])
					if !strings.Contains(strings.ReplaceAll(string(doc), ",", ""), line) {
						t.Error("missing high concurrency range", line)
					}
					if profile == "monitored" && g.Workers == 128 {
						for _, value := range []float64{p99, tail[35]} {
							if !strings.Contains(page, fmt.Sprintf("%.3f ms", value)) {
								t.Errorf("missing p99 on the benchmarks page for %s: %.3f ms", g.Route, value)
							}
						}
					}
				}
				if g.Workers != 8 || g.Route != "/items/42" {
					continue
				}
				var rates []float64
				for _, v := range g.Runs {
					rates = append(rates, v["rps"])
				}
				slices.Sort(rates)
				m := (rates[17] + rates[18]) / 2
				name := g.Server
				switch name {
				case "Shanraq":
					name = "shanraq readhttp"
				case "Shanraq (net/http)":
					name = "shanraq net/http"
				}
				line := fmt.Sprintf("| %s | %s | %.0f | %.0f | %.0f |", profile, name, rates[0], m, rates[35])
				if !strings.Contains(strings.ReplaceAll(string(doc), ",", ""), line) {
					t.Error("missing matched range", line)
				}
				if profile == "monitored" && (g.Server == "Shanraq" || g.Server == "Shanraq (net/http)") && !strings.Contains(home, fmt.Sprintf("%.0f", m)) {
					t.Error("incorrect homepage median", g.Server)
				}
			}
		}
	})
	t.Run("archived ranges", func(t *testing.T) {
		raw := []byte(get("/static/benchmarks-current.json"))
		var runs []jsontext.Value
		if err := json.Unmarshal(raw, &runs); err != nil || len(runs) != 6 {
			t.Fatal("expected six Apple M2 reports on AC power", err)
		}
		doc, err := os.ReadFile("../../docs/performance.md")
		if err != nil || !strings.Contains(string(doc), fmt.Sprintf("%x", sha256.Sum256(raw))) {
			t.Fatal("snapshot digest mismatch")
		}
		var previous time.Time
		rates := map[string][]float64{}
		var best int
		var highest float64
		for i, run := range runs {
			r := checkHTTPReport(t, run, "", currentM2)
			if !r.Date.After(previous) || r.Go != "go1.27.5" || r.CPUs != 8 {
				t.Fatal("unexpected run metadata")
			}
			previous = r.Date
			for _, g := range r.Groups {
				if g.Workers != 8 || g.Route != "/items/42" {
					continue
				}
				var batch []float64
				for _, v := range g.Runs {
					batch = append(batch, v["rps"])
				}
				rates[g.Server] = append(rates[g.Server], batch...)
				slices.Sort(batch)
				if g.Server == "Shanraq" && batch[3] > highest {
					best, highest = i, batch[3]
				}
			}
		}
		plain := strings.ReplaceAll(string(doc), ",", "")
		archive := strings.ReplaceAll(page, ",", "")
		if !strings.Contains(archive, fmt.Sprintf("run %d of 6", best+1)) || !strings.Contains(page, `href="/benchmarks?sample=current&amp;run=all"`) {
			t.Fatal("missing featured run or full results link")
		}
		for name, values := range rates {
			peakIndex := slices.Index(values, slices.Max(values))
			selected := slices.Clone(values[best*7 : (best+1)*7])
			slices.Sort(selected)
			line := fmt.Sprintf("| %s | %.0f | %.0f | %.0f |", benchmarkLabel(name), selected[0], selected[3], selected[6])
			if !strings.Contains(plain, line) {
				t.Errorf("missing featured range %s", line)
			}
			if name == "Shanraq" && !strings.Contains(archive, fmt.Sprintf("%.0f", selected[3])) {
				t.Error("incorrect featured median")
			}
			slices.Sort(values)
			median := (values[20] + values[21]) / 2
			peakRow := fmt.Sprintf("| %s | %.0f | %.0f | %d | %d |", benchmarkLabel(name), values[41], median, peakIndex/7+1, peakIndex%7+1)
			if !strings.Contains(plain, peakRow) {
				t.Errorf("missing peak source %s", peakRow)
			}
			line = fmt.Sprintf("| %s | %.0f | %.0f | %.0f |", benchmarkLabel(name), values[0], median, values[41])
			if !strings.Contains(plain, line) {
				t.Errorf("missing full range %s", line)
			}
			if name == "Shanraq" || name == "Shanraq-Read" {
				for _, value := range []float64{values[0], median, values[41]} {
					if !strings.Contains(archive, fmt.Sprintf("%.0f", value)) {
						t.Errorf("archive missing %s rate %.0f", name, value)
					}
				}
			}
		}
	})
	t.Run("peaks", func(t *testing.T) {
		for _, section := range []string{"/static/benchmarks-peak.json", "?sample=latest", "?sample=ci", "42 rounds", earlierM2, latestM2} {
			if !strings.Contains(page, section) {
				t.Fatal("missing benchmark context", section)
			}
		}
		raw := []byte(get("/static/benchmarks-peak.json"))
		var runs []jsontext.Value
		if err := json.Unmarshal(raw, &runs); err != nil || len(runs) != 6 {
			t.Fatal("expected six Apple M2 reports", err)
		}
		rates := map[string][]float64{}
		var previous time.Time
		var coldStarts, timedRequests int
		for i, run := range runs {
			revision := latestM2
			if i < 2 {
				revision = earlierM2
				name := []string{"m2-first", "m2"}[i]
				if strings.TrimSpace(get("/static/benchmarks-"+name+".json")) != string(run) {
					t.Fatal("earlier run changed", name)
				}
			}
			r := checkHTTPReport(t, run, "", revision)
			if !r.Date.After(previous) || r.Go != "go1.27.5" || r.CPUs != 8 {
				t.Fatal("invalid series metadata", i)
			}
			previous = r.Date
			for _, c := range r.Cold {
				coldStarts += len(c.First)
			}
			for _, group := range r.Groups {
				timedRequests += len(group.Runs) * r.Requests
				if group.Workers != 8 {
					continue
				}
				key := group.Server + group.Route
				for _, round := range group.Runs {
					rates[key] = append(rates[key], round["rps"])
				}
			}
		}
		doc, err := os.ReadFile("../../docs/performance.md")
		if err != nil || !strings.Contains(string(doc), fmt.Sprintf("%x", sha256.Sum256(raw))) {
			t.Fatal("check peak table and digest against the raw reports")
		}
		plain := strings.ReplaceAll(string(doc), ",", "")
		for _, total := range []string{fmt.Sprintf("**%d cold starts**", coldStarts), fmt.Sprintf("**%d timed warm requests**", timedRequests)} {
			if !strings.Contains(plain, total) {
				t.Errorf("missing combined total %s", total)
			}
		}
		archive := strings.ReplaceAll(page, ",", "")
		for key, samples := range rates {
			peak := slices.Max(samples)
			index := slices.Index(samples, peak)
			slices.Sort(samples)
			median := (samples[20] + samples[21]) / 2
			server, path, _ := strings.Cut(key, "/items")
			if path == "/42" && (server == "Shanraq" || server == "Shanraq-Read") {
				for _, value := range []float64{peak, median} {
					if !strings.Contains(archive, fmt.Sprintf("%.0f", value)) {
						t.Errorf("archive missing %s rate %.0f", key, value)
					}
				}
			}
			cell := fmt.Sprintf("| %.0f | %.0f | %d.%d |", peak, median, index/7+1, index%7+1)
			if !strings.Contains(plain, cell) {
				t.Errorf("documented results missing %s %s", key, cell)
			}
		}
	})
}

type httpReport struct {
	Contract  string    `json:"contract"`
	Profile   string    `json:"profile"`
	Date      time.Time `json:"date"`
	Framework string    `json:"framework"`
	Go        string    `json:"go"`
	Platform  string    `json:"platform"`
	CPU       string    `json:"cpu"`
	CPUs      int       `json:"cpus"`
	Procs     int       `json:"procs"`
	Revision  string    `json:"revision"`
	Run       string    `json:"run"`
	Requests  int       `json:"requests"`
	Warmup    int       `json:"warmup"`
	Cold      []struct {
		Server string    `json:"server"`
		Route  string    `json:"route"`
		First  []float64 `json:"first_us"`
		Launch []float64 `json:"launch_us"`
	} `json:"cold"`
	Groups []struct {
		Server  string               `json:"server"`
		Route   string               `json:"route"`
		Workers int                  `json:"workers"`
		Runs    []map[string]float64 `json:"runs"`
	} `json:"groups"`
}

func checkHTTPReport(t *testing.T, raw []byte, source, revision string) httpReport {
	t.Helper()
	var r httpReport
	sample := revision != ""
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if sample {
		day := "2026-12-15"
		if revision == currentM2 || revision == matchedM2 {
			day = "2026-12-17"
		}
		if r.CPU != "Apple M2" || r.Platform != "darwin/arm64" || r.Run != "" || r.Revision != revision || r.Date.UTC().Format("2006-01-02") != day {
			t.Fatal("unexpected local sample provenance")
		}
	} else if (source == "" && benchmarkRevision() != r.Revision) || !regexp.MustCompile("^[0-9]+$").MatchString(r.Run) {
		t.Fatal("snapshot and reproduction instructions disagree")
	}
	if r.Framework != r.Revision || !regexp.MustCompile("^[a-f0-9]{40}$").MatchString(r.Revision) || r.Date.IsZero() || r.Procs != 2 || r.CPUs < 1 || r.Requests != 10000 || r.Warmup != 500 {
		t.Fatal("snapshot and reproduction instructions disagree")
	}
	type key struct {
		server, route string
		workers       int
	}
	want := map[key]bool{}
	servers := []string{"Shanraq", "net-http", "Chi-v5.5.0", "Gin-v1.12.0", "Echo-v5.5.0", "Fiber-v3.7.0", "Goravel-Gin-v1.18.1"}
	title := "Seven"
	// Retain seven- and eight-server history. New reports require both Shanraq transports.
	if sample || source != "" || len(r.Cold) != 2*len(servers) {
		servers = append(servers, "Laravel-Go-v0.3.0")
		title = "Eight"
	}
	if sample || source != "" || len(r.Cold) == 18 {
		servers = append(servers, "Shanraq-Read")
		title = "Nine"
	}
	levels, rounds := []int{0, 1, 8}, 7
	if revision == matchedM2 {
		if r.Contract != "matched-get-id-v3" || (r.Profile != "monitored" && r.Profile != "basic") {
			t.Fatal("invalid matched profile")
		}
		servers[1], servers[len(servers)-1] = "net/http", "Shanraq (net/http)"
		levels, rounds = append(levels, 32, 128), 36
	}
	for _, name := range servers {
		for _, route := range []string{"/items/42", "/items"} {
			for _, workers := range levels {
				want[key{name, route, workers}] = true
			}
		}
	}
	for _, c := range r.Cold {
		k := key{c.Server, c.Route, 0}
		if !want[k] || len(c.First) != rounds || len(c.Launch) != rounds {
			t.Fatal(k)
		}
		delete(want, k)
		for i, v := range c.First {
			if v <= 0 || v > c.Launch[i] {
				t.Fatal(k, i)
			}
		}
	}
	for _, g := range r.Groups {
		k := key{g.Server, g.Route, g.Workers}
		if g.Workers == 0 || !want[k] || len(g.Runs) != rounds {
			t.Fatal(k)
		}
		delete(want, k)
		for i, v := range g.Runs {
			if v["rps"] <= 0 || v["bytes"] <= 0 || v["allocs"] <= 0 || v["p50_us"] <= 0 || v["p50_us"] > v["p95_us"] || v["p95_us"] > v["p99_us"] {
				t.Fatal(k, i, v)
			}
		}
	}
	if len(want) > 0 {
		t.Fatal("missing results", want)
	}
	if sample {
		return r
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "# %s-server HTTP comparison\n\n[Shanraq %s](https://github.com/DauletBai/shanraq.com/tree/%s) · [CI run %s](https://github.com/DauletBai/shanraq.com/actions/runs/%s) · %s UTC\n\n", title, r.Framework[:8], r.Framework, r.Run, r.Run, r.Date.UTC().Format("2006-01-02"))
	fmt.Fprintf(&summary, "%s · %s · %s · %d logical CPUs · GOMAXPROCS=%d\n\n", r.Go, r.Platform, r.CPU, r.CPUs, r.Procs)
	fmt.Fprintf(&summary, "[All samples](../../cmd/site/static/benchmarks.json) · [Methodology](../performance.md#cold-and-warm-http-benchmarks)\n\nSHA-256 `%x`\n\n", sha256.Sum256(raw))
	summary.WriteString("Each cell shows the minimum, median and maximum across seven rounds. Cold measures the first response. Warm columns use eight workers.\n")
	for _, route := range []string{"/items/42", "/items"} {
		fmt.Fprintf(&summary, "\n## GET %s\n\n| Server | Cold (µs) | Warm requests/s | Warm p95 (µs) |\n| --- | ---: | ---: | ---: |\n", route)
		for _, g := range r.Groups {
			if g.Route != route || g.Workers != 8 {
				continue
			}
			var cold, rps, p95 []float64
			for _, c := range r.Cold {
				if c.Route == route && c.Server == g.Server {
					cold = c.First
				}
			}
			for _, v := range g.Runs {
				rps = append(rps, v["rps"])
				p95 = append(p95, v["p95_us"])
			}
			slices.Sort(cold)
			slices.Sort(rps)
			slices.Sort(p95)
			fmt.Fprintf(&summary, "| %s | %.2f / %.2f / %.2f | %.0f / %.0f / %.0f | %.2f / %.2f / %.2f |\n",
				benchmarkLabel(g.Server), cold[0], cold[3], cold[6], rps[0], rps[3], rps[6], p95[0], p95[3], p95[6])
		}
	}
	const doc = "../../docs/benchmarks/current.md"
	if source != "" {
		if err := os.WriteFile(doc, []byte(summary.String()), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("static/benchmarks.json", raw, 0644); err != nil {
			t.Fatal(err)
		}
	} else if got, err := os.ReadFile(doc); err != nil || string(got) != summary.String() {
		t.Fatal("benchmark report and documented medians disagree")
	}
	return r
}

func TestJSONCommandReference(t *testing.T) {
	h := routes(t.Context(), new(shanraq.Mux))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/cli", nil))
	for _, part := range []string{`href="#json"`, `<section id="json">`, "shnrq json products", "internal/products/json_gen.go"} {
		if !strings.Contains(w.Body.String(), part) {
			t.Errorf("missing CLI reference %s", part)
		}
	}
}

// Check the monitored comparison independently of the plain chart data.
func TestProductionTransportTable(t *testing.T) {
	raw, err := os.ReadFile("../../docs/benchmarks/production-transport-m2.json")
	if err != nil {
		t.Fatal(err)
	}
	var report httpReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	median := func(server, route, metric string) float64 {
		t.Helper()
		for _, g := range report.Groups {
			if g.Server != server || g.Route != route || g.Workers != 8 || len(g.Runs) != 8 {
				continue
			}
			var values []float64
			for _, run := range g.Runs {
				values = append(values, run[metric])
			}
			slices.Sort(values)
			return (values[3] + values[4]) / 2
		}
		t.Fatalf("missing %s %s", server, route)
		return 0
	}
	w := httptest.NewRecorder()
	routes(t.Context(), new(shanraq.Mux)).ServeHTTP(w, httptest.NewRequest("GET", "/benchmarks", nil))
	page := strings.ReplaceAll(w.Body.String(), ",", "")
	for suffix, label := range map[string]string{"": "shanraq net/http", "-read": "shanraq readhttp"} {
		for _, route := range []string{"/items/42", "/items"} {
			row := fmt.Sprintf(`<th scope="row">%s</th><td>%s</td>`, label, route)
			for i, key := range []string{"allocs", "bytes", "p99_us"} {
				digits := []int{2, 0, 1}[i]
				row += fmt.Sprintf("<td>%.*f → %.*f</td>", digits, median("reference"+suffix, route, key), digits, median("candidate"+suffix, route, key))
			}
			if !strings.Contains(page, row) {
				t.Errorf("incorrect production measurements, expected %s", row)
			}
		}
	}
}
