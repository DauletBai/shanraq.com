package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCanaryPolicy(t *testing.T) {
	for _, policy := range []canaryPlan{
		{minimum: 0, maxP95: time.Second},
		{minimum: 1, maxP95: time.Microsecond},
		{minimum: 1, maxP95: time.Second, maxErrors: math.NaN()},
		{minimum: 1, maxP95: time.Second, maxErrors: -1},
		{minimum: 1, maxP95: time.Second, maxErrors: 101},
	} {
		if policy.configure("unused", "v1", "v2") == nil {
			t.Fatal("accepted invalid policy")
		}
	}
	for _, line := range []string{"", "old 5 20 0 1", "id 25 20 0 1", "id 5 20 0", "id 5 20 0 1 extra", "id 5 20 -1 1", "id 5 20 21 1", "id 5 20 0 0", "id 5 0 0 1", "id 5 a 0 10"} {
		if _, err := readSample(line, "id", 5, false); err == nil {
			t.Fatalf("accepted %q", line)
		}
	}
	if got, err := readSample("id 5 100 1 500\n", "id", 5, false); err != nil || got != (stageReport{Percent: 5, trafficSample: trafficSample{100, 1, 500}}) {
		t.Fatal(got, err)
	}
}

func TestCanary(t *testing.T) {
	for _, tc := range []struct {
		fault, outcome string
		stages         int
	}{
		{"none", "promoted", 4},
		{"errors", "rolled_back", 2},
		{"slow", "rolled_back", 3},
		{"empty", "rolled_back", 1},
		{"few", "rolled_back", 4},
		{"cancel", "rolled_back", 1},
		{"unknown metrics", "rolled_back", 1},
		{"reset", "rolled_back", 1},
		{"conflict", "rejected", 0},
		{"later conflict", "rolled_back", 2},
		{"wrong release", "rolled_back", 1},
		{"old at full", "rolled_back", 4},
		{"unhealthy", "rolled_back", 1},
		{"failed recovery", "manual_intervention", 1},
		{"lost commit", "manual_intervention", 4},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				weight, steps, aborts, commits := 0, 0, 0, 0
				c := canaryPlan{minimum: 20, maxP95: 500 * time.Millisecond, maxErrors: 1}
				c.call = func(step context.Context, action string, pct int) (stageReport, error) {
					if step.Err() != nil {
						t.Fatal("expired adapter context", action)
					}
					switch action {
					case "step":
						if tc.fault == "conflict" || tc.fault == "later conflict" && pct == 50 {
							return stageReport{}, errUnchanged
						}
						if want := []int{5, 25, 50, 100}[steps]; want != pct {
							t.Fatalf("got %d want %d", pct, want)
						}
						steps++
						weight = pct
						if tc.fault == "cancel" {
							cancel()
						}
					case "stats":
						if pct != weight {
							t.Fatal("stale stats")
						}
						s := stageReport{Percent: pct, trafficSample: trafficSample{100, 1, 500}}
						switch tc.fault {
						case "empty":
							s = stageReport{Percent: pct}
						case "errors":
							if pct == 25 {
								s.Errors = 2
							}
						case "slow":
							if pct == 50 {
								s.P95 = 501
							}
						case "few":
							if pct == 100 {
								s.Requests = 19
							}
						case "unknown metrics", "failed recovery":
							return stageReport{}, errors.New("metrics missing")
						case "reset":
							if time.Since(start) > 3*time.Second {
								s.Requests = 99
							}
						}
						return s, nil
					case "commit":
						commits++
						if weight != 100 || pct != 100 {
							t.Fatal("premature commit")
						}
						if tc.fault == "lost commit" {
							return stageReport{}, errors.New("lost confirmation")
						}
					case "abort":
						aborts++
						if pct != 0 {
							t.Fatal("invalid abort")
						}
						if tc.fault == "failed recovery" || tc.fault == "lost commit" {
							return stageReport{}, errUnchanged
						}
						weight = 0
					default:
						t.Fatalf("unknown command %s", action)
					}
					return stageReport{}, nil
				}
				p := rollout{current: "http://old", candidate: "http://new", via: "http://front", from: "v1", to: "v2", canary: &c, client: probeClient(), observe: 4 * time.Second, timeout: time.Second}
				p.client.Transport = probeTransport(func(req *http.Request) (*http.Response, error) {
					id, status := "v1", 200
					if req.URL.Host == "new" || req.URL.Host == "front" && (weight == 100 || weight > 0 && req.URL.Path == "/readyz") {
						id = "v2"
					}
					if req.URL.Host == "front" && weight > 0 {
						if tc.fault == "wrong release" {
							id = "v3"
						}
						if tc.fault == "old at full" && weight == 100 {
							id = "v1"
						}
					}
					if req.URL.Host == "new" && weight > 0 && tc.fault == "unhealthy" {
						status = 503
					}
					h := http.Header{"Content-Type": {"application/json"}, "X-Shanraq-Release": {id}}
					return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
				})
				report := p.execute(ctx)
				if report.Outcome != tc.outcome || steps != tc.stages || len(report.Stages) != tc.stages || (report.Outcome == "promoted") != (report.Failure == "") {
					t.Fatalf("steps %d: %+v", steps, report)
				}
				wantAbort := tc.outcome == "rolled_back" || tc.outcome == "manual_intervention"
				if (aborts == 1) != wantAbort || (commits == 1) != (tc.fault == "none" || tc.fault == "lost commit") {
					t.Fatalf("aborts %d commits %d", aborts, commits)
				}
			})
		})
	}
}
