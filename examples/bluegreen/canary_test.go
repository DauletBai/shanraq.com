package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const rolloutID = "0123456789abcdef0123456789abcdef"

func TestCanaryRouting(t *testing.T) {
	for _, protocol := range []string{"canary-v1", "canary-v2"} {
		t.Run(protocol, func(t *testing.T) { testRouting(t, protocol) })
	}
}

func testRouting(t *testing.T, protocol string) {
	start := func(id string, status int) *backend {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		t.Cleanup(s.Close)
		return target(id + "@" + s.Listener.Addr().String())
	}
	r := &router{blue: start("v1", 200), green: start("v2", 503)}
	r.active.Store(&route{live: r.blue})
	command := func(id, action string, pct int) string {
		return r.command([]string{protocol, "v1", "v2", id, action, fmt.Sprint(pct)})
	}
	if command(rolloutID, "step", 25) != "unchanged" {
		t.Fatal("skipped first stage")
	}
	for _, weight := range []int{5, 25, 50, 100} {
		if command(rolloutID, "step", weight) != "ok" {
			t.Fatal(weight)
		}
		if r.change("v1", "v2") || command(strings.Repeat("f", 32), "abort", 0) != "unchanged" ||
			command(rolloutID, "step", weight) != "unchanged" || command(rolloutID, "stats", weight+1) != "unchanged" {
			t.Fatal("accepted conflicting control request")
		}
		if weight < 100 && command(rolloutID, "commit", 100) != "unchanged" {
			t.Fatal("premature commit")
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 25 {
					for _, path := range []string{"/healthz", "/", "/checkout"} {
						req := httptest.NewRequest("POST", path, nil)
						if path == "/" {
							req.Header.Set("User-Agent", "shnrq-probe/1")
						}
						rec := httptest.NewRecorder()
						r.ServeHTTP(rec, req)
						if rec.Code != 200 && rec.Code != 503 {
							t.Error(rec.Code)
						}
					}
				}
			})
		}
		wg.Wait()
		result := command(rolloutID, "stats", weight)
		if !strings.HasPrefix(result, fmt.Sprintf("%s %d %d %d ", rolloutID, weight, weight, weight)) {
			t.Fatal(result)
		}
		if protocol == "canary-v2" {
			fields := strings.Fields(result)
			if len(fields) != 8 || fields[5] != fmt.Sprint(100-weight) || fields[6] != "0" || (fields[7] == "0") != (weight == 100) {
				t.Fatalf("bad baseline: %q", result)
			}
			if r.command([]string{"canary-v1", "v1", "v2", rolloutID, "abort", "0"}) != "unchanged" {
				t.Fatal("legacy command changed an adaptive route")
			}
		}
	}
	if command(rolloutID, "commit", 100) != "ok" || r.active.Load().live != r.green || r.active.Load().stage != nil {
		t.Fatal("did not commit")
	}
	if command(rolloutID, "abort", 0) != "unchanged" {
		t.Fatal("rolled back a committed change")
	}
}

func TestCanaryIsolation(t *testing.T) {
	r := &router{blue: &backend{id: "v1"}, green: &backend{id: "v2"}}
	r.active.Store(&route{live: r.blue})
	command := func(args string) string {
		return r.command(strings.Fields("canary-v1 v1 v2 " + rolloutID + " " + args))
	}
	if command("step 5") != "ok" {
		t.Fatal("first stage")
	}
	old := r.active.Load().stage
	for range 19 {
		old.record(10*time.Millisecond+time.Microsecond, false)
	}
	old.record(2*time.Second, true)
	if got := command("stats 5"); got != rolloutID+" 5 20 1 11" {
		t.Fatal(got)
	}
	if command("step 25") != "ok" {
		t.Fatal("next stage")
	}
	old.record(time.Second, true)
	if got := command("stats 25"); got != rolloutID+" 25 0 0 0" {
		t.Fatal(got)
	}
	if command("abort 0") != "ok" || r.active.Load().live != r.blue || r.active.Load().stage != nil {
		t.Fatal("rollback")
	}
}
