//go:build alloccheck && !race

package readhttp

import (
	"bufio"
	"context"
	"strings"
	"testing"
)

func TestHeaderAllocationBudget(t *testing.T) {
	h := learned(t)
	var src strings.Reader
	br := bufio.NewReader(&src)
	got := testing.AllocsPerRun(1000, func() {
		src.Reset("GET /items/42?page=1 HTTP/1.1\r\n" + publicHeaders)
		br.Reset(&src)
		r, err := h.read(br)
		if err != nil || !allowed(r) {
			t.Fatalf("unexpected request: %v", err)
		}
	})
	if got > 4 {
		t.Fatalf("got %.2f allocations per repeated header block, budget 4", got)
	}
}

func TestScanAllocationBudget(t *testing.T) {
	h := learned(t)
	for _, input := range []string{
		"GET /items/42 HTTP/1.1\r\n" + publicHeaders,
		"HEAD /items/73?q=abc%20def HTTP/1.1\r\n" + publicHeaders,
	} {
		wire := []byte(input)
		got := testing.AllocsPerRun(1000, func() {
			m, n := h.scan(wire)
			if n != len(wire) || m.pathEnd < 0 || len(m.target) == 0 {
				t.Fatal("missing scan result")
			}
		})
		if got != 0 {
			t.Fatalf("scan allocated %.2f times, budget 0", got)
		}
	}
}

// Measure groups so the shared cost of issuing fresh request scopes is
// included even though AllocsPerRun rounds down to a whole allocation.
func TestLifecycleAllocationBudget(t *testing.T) {
	const requests = 1024
	for _, tc := range []struct {
		name    string
		observe func(context.Context)
		limit   float64
	}{
		{"JSON", nil, 5.25},
		{"Err", func(c context.Context) { _ = c.Err() }, 5.25},
		{"Done", func(c context.Context) { _ = c.Done() }, 8.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := replayHandler(tc.observe)
			got := testing.AllocsPerRun(10, func() { replay(t, h, requests) }) / requests
			if got > tc.limit {
				t.Fatalf("got %.3f allocations per request, budget %.2f", got, tc.limit)
			}
		})
	}
}
