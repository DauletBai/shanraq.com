package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPercentiles(t *testing.T) {
	data := make([]time.Duration, 100)
	for i := range data {
		data[i] = time.Duration(100-i) * time.Microsecond
	}
	got := summarize(data, 2*time.Second)
	if got != (sample{50, 50, 95, 99}) {
		t.Fatal(got)
	}
	if got := summarize([]time.Duration{time.Second}, time.Second); got.P99 != 1e6 {
		t.Fatal(got)
	}
}

func TestUpperTailNearestRank(t *testing.T) {
	data := make([]time.Duration, 524288)
	for i := range data {
		data[i] = time.Duration(i+1) * time.Microsecond
	}
	for _, tc := range []struct{ n, p999, p9999 int }{
		{1, 1, 1},
		{9999, 9990, 9999},
		{10000, 9990, 9999},
		{10001, 9991, 10000},
		{524288, 523764, 524236},
	} {
		v := data[:tc.n]
		if a, b := upperTailUS(v, 1000), upperTailUS(v, 10000); a != float64(tc.p999) || b != float64(tc.p9999) {
			t.Errorf("n=%d got p99.9=%v p99.99=%v", tc.n, a, b)
		}
	}
}

func TestCompare(t *testing.T) {
	cfg := settings{Workers: 1, Requests: 10, Warmup: 1, Runs: 3}
	report := func(s sample) reportData {
		r := newReport(cfg)
		r.Samples["json"] = []sample{s, {1, 1, 1e6, 1e7}, s}
		return r
	}
	base := report(sample{100, 1, 10, 20})
	if err := compare(base, report(sample{80, 1, 12, 24}), 20); err != nil {
		t.Fatal(err)
	}
	if err := compare(base, report(sample{79, 1, 13, 25}), 20); err == nil || !strings.Contains(err.Error(), "RPS") || !strings.Contains(err.Error(), "p95") || !strings.Contains(err.Error(), "p99") {
		t.Fatal(err)
	}
	for _, change := range []func(*reportData){
		func(r *reportData) { r.Settings.Runs++ },
		func(r *reportData) { r.Environment = "different" },
		func(r *reportData) { delete(r.Samples, "json") },
		func(r *reportData) { r.Samples["json"] = r.Samples["json"][:2] },
		func(r *reportData) { r.Samples["json"][1] = sample{} },
	} {
		invalid := report(sample{100, 1, 10, 20})
		change(&invalid)
		if compare(base, invalid, 20) == nil {
			t.Fatal("accepted an invalid baseline")
		}
	}
}

func TestCases(t *testing.T) {
	cases, stop, err := start(local())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cfg := settings{Workers: 3, Warmup: 5, Requests: 11, Runs: 1}
	for _, c := range cases {
		s, err := c.measure(t.Context(), cfg)
		if err != nil || s.RPS <= 0 || s.P50 <= 0 || s.P50 > s.P95 || s.P95 > s.P99 {
			t.Fatal(c.name, s, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cases[0].measure(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestValidationAndWarmup(t *testing.T) {
	var n atomic.Int64
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if n.Add(1) > 15 {
			w.WriteHeader(500)
		}
		io.WriteString(w, lookup.want)
	})
	cases, stop, err := start(target{"test", &http.Server{Handler: h}, []workload{lookup}})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cfg := settings{Workers: 3, Warmup: 5, Requests: 10, Runs: 1}
	var baseline int64
	if _, err := cases[0].measureWithBaseline(t.Context(), cfg, func() error {
		baseline = n.Load()
		return nil
	}); err != nil || n.Load() != 15 || baseline != 5 {
		t.Fatal(baseline, n.Load(), err)
	}
	if _, err := cases[0].measure(t.Context(), cfg); err == nil {
		t.Fatal("counted an HTTP error")
	}
	for _, bad := range []settings{{}, {1, 0, 10, 1}, {1, 1, 0, 1}, {10, 1, 1, 1}, {1, 1, 1, -1}} {
		if bad.validate() == nil {
			t.Fatal(bad)
		}
	}
}

// Profile the server side alone. Exclude network and load generator work.
type sink struct{ header http.Header }

func (s *sink) Header() http.Header         { return s.header }
func (s *sink) WriteHeader(int)             {}
func (s *sink) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkWorkload(b *testing.B) {
	app := local()
	h := app.server.(*http.Server).Handler
	for _, tc := range app.tests {
		b.Run(tc.name, func(b *testing.B) {
			method := "GET"
			if tc.body != "" {
				method = "POST"
			}
			base := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				base.Header.Set("Content-Type", tc.media)
			}
			check := httptest.NewRecorder()
			h.ServeHTTP(check, base)
			if check.Code != 200 || check.Body.String() != tc.want {
				b.Fatal(check.Code, check.Body)
			}
			w := &sink{make(http.Header)}
			r := new(http.Request)
			reader := strings.NewReader(tc.body)
			body := io.NopCloser(reader)
			b.ReportAllocs()
			pprof.Do(b.Context(), pprof.Labels("scenario", tc.name), func(context.Context) {
				for b.Loop() {
					*r = *base
					if tc.body != "" {
						reader.Reset(tc.body)
						r.Body = body
					}
					clear(w.header)
					h.ServeHTTP(w, r)
				}
			})
		})
	}
}

func TestInvalidBody(t *testing.T) {
	for _, bad := range []string{"text/html", "application/json"} {
		t.Run(bad, func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", bad)
				if bad != lookup.media {
					io.WriteString(w, lookup.want)
					return
				}
				fmt.Fprint(w, `{"id":"wrong"}`)
			})
			cases, stop, err := start(target{"invalid", &http.Server{Handler: h}, []workload{lookup}})
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			if _, err := cases[0].measure(t.Context(), settings{1, 1, 2, 1}); err == nil {
				t.Fatal("incorrect response passed")
			}
		})
	}
}

func TestJSONPair(t *testing.T) {
	pair := jsonPair()
	if len(pair) != 2 || pair[0].name != "Shanraq" || pair[1].name != "net-http" {
		t.Fatal("expected Shanraq and net/http")
	}
	for _, app := range pair {
		w := httptest.NewRecorder()
		app.server.(*http.Server).Handler.ServeHTTP(w, httptest.NewRequest("GET", "/items/other%22id", nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != `{"id":"other\"id"}` {
			t.Errorf("%s returned %d %v %s", app.name, w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestThroughputSpread(t *testing.T) {
	for _, tc := range []struct {
		rates []float64
		want  float64
	}{
		{[]float64{42}, 0},
		{[]float64{110, 90, 100, 10000, 95}, 10},
		{[]float64{130, 90, 70, 110}, 20},
	} {
		before := slices.Clone(tc.rates)
		if got := relativeMAD(tc.rates); got != tc.want || !slices.Equal(tc.rates, before) {
			t.Fatalf("rates %v became %v, MAD %v, want %v", before, tc.rates, got, tc.want)
		}
	}
}

func TestResumeReport(t *testing.T) {
	cfg := settings{Workers: 1, Requests: 10, Warmup: 1, Runs: 2}
	cases := []activeCase{{name: "json"}}
	first := sample{100, 1, 10, 20}
	newPartial := func() reportData {
		r := newReport(cfg)
		r.Settings.Runs = 1
		r.Samples["json"] = []sample{first}
		return r
	}
	r := newReport(cfg)
	if err := r.resume(newPartial(), cases); err != nil || r.Settings != cfg || !slices.Equal(r.Samples["json"], []sample{first}) {
		t.Fatalf("could not continue report: %v, %+v", err, r)
	}
	for _, change := range []func(*reportData){
		func(p *reportData) { p.Environment = "other" },
		func(p *reportData) { p.Settings.Warmup++ },
		func(p *reportData) { p.Settings.Runs = 2; p.Samples["json"] = []sample{first, first} },
		func(p *reportData) { p.Samples = map[string][]sample{"other": {first}} },
		func(p *reportData) { p.Samples["json"] = nil },
		func(p *reportData) { p.Samples["json"][0].P99 = 0 },
	} {
		bad := newPartial()
		change(&bad)
		dst := newReport(cfg)
		if dst.resume(bad, cases) == nil || len(dst.Samples) != 0 {
			t.Fatal("accepted invalid partial report")
		}
	}
}
