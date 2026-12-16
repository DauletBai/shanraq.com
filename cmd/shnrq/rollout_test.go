package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRolloutArguments(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{
		{"-current", "http://front/"}, {"-candidate", "http://blue"}, {"-host", "a/b"},
		{"-current", "https://user:secret@blue"}, {"-to", "-help"}, {"-from", "v2"},
		{"-smoke", "//example.org"}, {"-smoke", "/foo?token=secret"}, {"-smoke", "https://example.org"},
		{"-timeout", "0"}, {"-observe", "0"}, {"-switch", "relative"},
	} {
		args := []string{"-current", "http://blue", "-candidate", "http://green", "-from", "v1", "-to", "v2", "-switch", path}
		args = append(args, extra...)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := runRollout(ctx, append(args, "http://front"), io.Discard)
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "rollout rejected") {
			t.Errorf("%v: %v", extra, err)
		}
	}
}

func TestRollout(t *testing.T) {
	for _, tc := range []struct {
		fault, outcome string
		changes        int
	}{
		{"none", "promoted", 1},
		{"candidate", "rejected", 0},
		{"previous", "rejected", 0},
		{"unexpected front", "rejected", 0},
		{"smoke before", "rejected", 0},
		{"conflict", "rejected", 1},
		{"cancel", "rolled_back", 2},
		{"lost confirmation", "rolled_back", 2},
		{"timeout", "rolled_back", 2},
		{"readiness", "rolled_back", 2},
		{"smoke after", "rolled_back", 2},
		{"wrong release", "rolled_back", 2},
		{"fallback down", "manual_intervention", 1},
		{"rollback failed", "manual_intervention", 2},
		{"other deployment", "manual_intervention", 2},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				active := "v1"
				changes, checks := 0, 0
				p := rollout{current: "http://blue", candidate: "http://green", via: "http://front", from: "v1", to: "v2", host: "app.test", smoke: "/catalog", timeout: time.Second, observe: time.Second, client: probeClient()}
				p.client.Transport = probeTransport(func(req *http.Request) (*http.Response, error) {
					if req.Host != p.host || req.Method != "GET" || req.Header.Get("Cache-Control") != "no-cache" {
						t.Fatal("incorrect probe")
					}
					status := 200
					id := "v1"
					switch req.URL.Host {
					case "blue":
						if tc.fault == "previous" || changes > 0 && tc.fault == "fallback down" {
							status = 503
						}
					case "green":
						id = "v2"
						if tc.fault == "candidate" || tc.fault == "smoke before" && req.URL.Path == p.smoke {
							status = 503
						}
					case "front":
						id = active
						if tc.fault == "unexpected front" {
							id = "other"
						}
						if active == "v2" && req.URL.Path == "/healthz" {
							checks++
						}
						if active == "v2" && checks >= 2 {
							switch tc.fault {
							case "wrong release":
								id = "other"
							case "smoke after":
								if req.URL.Path == p.smoke {
									status = 500
								}
							case "other deployment":
								active = "v3"
								id = active
							case "readiness", "fallback down", "rollback failed":
								if req.URL.Path == "/readyz" {
									status = 503
								}
							}
						}
					default:
						t.Fatal(req.URL.Host)
					}
					h := http.Header{"Content-Type": {"application/json"}, "X-Shanraq-Release": {id}}
					return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
				})
				p.switchRoute = func(step context.Context, from, to string) error {
					changes++
					if step.Err() != nil || changes > 2 || changes == 1 && (from != "v1" || to != "v2") || changes == 2 && (from != "v2" || to != "v1") {
						t.Fatal("invalid switch", from, to, step.Err())
					}
					if active != from || tc.fault == "conflict" {
						return errUnchanged
					}
					if changes == 2 && tc.fault == "rollback failed" {
						return errors.New("failed")
					}
					active = to
					if changes == 1 {
						switch tc.fault {
						case "cancel":
							cancel()
						case "lost confirmation":
							return errors.New("unknown")
						case "timeout":
							<-step.Done()
							return step.Err()
						}
					}
					return nil
				}
				r := p.execute(ctx)
				if r.Outcome != tc.outcome || changes != tc.changes || (r.Failure == "") != (tc.outcome == "promoted") || (r.Recovery != "") != (tc.outcome == "manual_intervention") {
					t.Fatalf("%+v, changes %d", r, changes)
				}
				if r.Outcome == "promoted" && (active != "v2" || r.Checks != 3) || r.Outcome == "rolled_back" && active != "v1" || tc.fault == "other deployment" && active != "v3" {
					t.Fatal(active, r)
				}
			})
		})
	}
}
