package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func adaptivePolicy() canaryPlan {
	return canaryPlan{adaptive: true, minimum: 20, maxErrors: 1, maxP95: 500 * time.Millisecond, growth: 25, slack: 2 * time.Millisecond, rise: 0.5}
}

func TestAdaptivePolicy(t *testing.T) {
	for _, bad := range []func(*canaryPlan){
		func(c *canaryPlan) { c.growth = math.NaN() },
		func(c *canaryPlan) { c.growth = math.Inf(1) },
		func(c *canaryPlan) { c.rise = -1 },
		func(c *canaryPlan) { c.rise = 101 },
		func(c *canaryPlan) { c.slack = time.Microsecond },
	} {
		c := adaptivePolicy()
		bad(&c)
		if c.configure("unused", "a", "b") == nil {
			t.Fatal("invalid adaptive policy accepted")
		}
	}
	for _, line := range []string{"id 5 20 0 1", "id 5 20 0 1 20 0", "id 5 20 0 1 20 21 4", "id 5 20 0 1 0 0 1", "id 5 20 0 1 20 0 1 extra"} {
		if _, err := readSample(line, "id", 5, true); err == nil {
			t.Fatal(line)
		}
	}
	if _, err := readSample("id 100 20 0 1 1 0 1", "id", 100, true); err == nil {
		t.Fatal("accepted new baseline at 100%")
	}
	if _, err := readSample("id 5 20 0 1 95 0 1", "id", 5, false); err == nil {
		t.Fatal("v1 accepted v2 metrics")
	}
	c := adaptivePolicy()
	for _, tc := range []struct {
		name                string
		candidate, baseline trafficSample
		want                stageDecision
		reason              string
	}{
		{"fast", trafficSample{40, 0, 100}, trafficSample{40, 0, 100}, advanceEarly, ""},
		{"small", trafficSample{39, 0, 99}, trafficSample{40, 0, 100}, advance, ""},
		{"equal limits", trafficSample{200, 2, 125}, trafficSample{400, 2, 100}, advance, ""},
		{"noise", trafficSample{40, 0, 3}, trafficSample{40, 0, 1}, advance, ""},
		{"growth", trafficSample{40, 0, 126}, trafficSample{40, 0, 100}, waitForData, "p95 above baseline"},
		{"error rise", trafficSample{100, 1, 100}, trafficSample{500, 1, 100}, waitForData, "error rate above baseline"},
		{"absolute p95", trafficSample{20, 0, 501}, trafficSample{}, waitForData, "p95 above limit"},
		{"absolute errors", trafficSample{20, 1, 5}, trafficSample{20, 2, 10}, waitForData, "error rate above limit"},
	} {
		got, reason := c.evaluate(stageReport{Percent: 5, trafficSample: tc.candidate, Baseline: &tc.baseline})
		if got != tc.want || !strings.Contains(reason, tc.reason) || tc.reason == "" && reason != "" {
			t.Errorf("%s: %v %q", tc.name, got, reason)
		}
	}
}

func TestAdaptiveProgress(t *testing.T) {
	for _, tc := range []struct {
		name, window string
		elapsed      int64
		failure      string
	}{
		{"healthy", "accelerated", 2000, ""},
		{"normal", "standard", 4000, ""},
		{"slow start", "extended", 6000, ""},
		{"no baseline", "extended", 8000, "insufficient baseline"},
		{"reset", "standard", 4000, "baseline counters reset"},
		{"late regression", "standard", 2000, "100%: candidate p95 above baseline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := adaptivePolicy()
				weight, aborts, commits := 0, 0, 0
				var start time.Time
				c.call = func(ctx context.Context, action string, pct int) (stageReport, error) {
					switch action {
					case "step":
						start = time.Now()
						weight = pct
					case "stats":
						s := stageReport{Percent: pct, trafficSample: trafficSample{50, 0, 90}, Baseline: &trafficSample{100, 0, 100}}
						if pct == 100 {
							s.Baseline = &trafficSample{}
							if tc.name == "late regression" {
								s.P95 = 150
							}
						} else {
							switch tc.name {
							case "normal":
								s.P95 = 105
							case "slow start":
								if time.Since(start) <= 4*time.Second {
									s.Requests = 10
								}
							case "no baseline":
								s.Baseline = &trafficSample{}
							case "reset":
								s.P95 = 110
								if time.Since(start) >= 4*time.Second {
									s.Baseline.Requests = 99
								}
							}
						}
						return s, nil
					case "abort":
						weight = 0
						aborts++
					case "commit":
						commits++
					default:
						t.Fatal(action)
					}
					return stageReport{}, nil
				}
				p := rollout{current: "http://old", candidate: "http://new", via: "http://front", from: "v1", to: "v2", canary: &c, client: probeClient(), observe: 4 * time.Second}
				p.client.Transport = probeTransport(func(req *http.Request) (*http.Response, error) {
					id := "v1"
					if req.URL.Host == "new" || req.URL.Host == "front" && weight == 100 {
						id = "v2"
					}
					h := http.Header{"Content-Type": {"application/json"}, "X-Shanraq-Release": {id}}
					return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
				})
				r := p.progress(t.Context(), rolloutReport{Outcome: "rejected"})
				last := r.Stages[len(r.Stages)-1]
				stage := r.Stages[0]
				if tc.name == "late regression" {
					stage = last
				}
				if stage.Window != tc.window || stage.Elapsed != tc.elapsed {
					t.Fatal(stage)
				}
				if tc.failure != "" {
					if !strings.Contains(r.Failure, tc.failure) || r.Outcome != "rolled_back" || aborts != 1 || commits != 0 {
						t.Fatal(r)
					}
				} else if r.Outcome != "promoted" || commits != 1 || aborts != 0 || len(r.Stages) != 4 || last.Elapsed != 4000 || last.BaselineStage != 50 || last.Baseline.P95 != 100 {
					t.Fatal(r)
				}
			})
		})
	}
}
