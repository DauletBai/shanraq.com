//go:build alloccheck && !race

package readhttp

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"shanraq.com/internal/respond"
	"shanraq.com/observe"
	"shanraq.com/security"
)

// Isolate writes after the monitor pool and response buffers warm up.
// Converting the string to []byte in either writer would allocate per call.
func TestMonitoredStringAllocationBudget(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			size, kept := 32<<10, 32<<10
			if method == http.MethodHead {
				size, kept = bodyLimit, sniffLimit
			}
			text := strings.Repeat("x", size)
			h := observe.New(observe.Options{}).Measure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if n, err := io.WriteString(w, text); n != size || err != nil {
					t.Fatalf("wrote %d bytes: %v", n, err)
				}
			}))
			r := &http.Request{Method: method}
			w := response{header: make(http.Header)}
			got := testing.AllocsPerRun(100, func() {
				w.reset()
				w.head = method == http.MethodHead
				h.ServeHTTP(&w, r)
			})
			if got != 0 || w.length != size || len(w.body) != kept {
				t.Fatalf("allocations %.2f, length %d, buffered %d", got, w.length, len(w.body))
			}
		})
	}
}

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
		{"JSON", nil, 5.10},
		{"Err", func(c context.Context) { _ = c.Err() }, 5.10},
		{"Done", func(c context.Context) { _ = c.Done() }, 8.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := replayHandler(tc.observe)
			got := testing.AllocsPerRun(10, func() { replay(t, h, requests) }) / requests
			t.Logf("%.3f allocations per request", got)
			if got > tc.limit {
				t.Fatalf("got %.3f allocations per request, budget %.2f", got, tc.limit)
			}
		})
	}
}

func TestPublicAllocationBudget(t *testing.T) {
	const requests = 1024
	m := replayPublic()
	got := testing.AllocsPerRun(10, func() { replay(t, m, requests) }) / requests
	t.Logf("%.3f allocations per request", got)
	if got > 1.10 {
		t.Fatalf("got %.3f allocations per public lookup, budget 1.10", got)
	}
}

func TestPipelineAllocationBudget(t *testing.T) {
	m := replayPublic()
	m.BatchWrites = true
	input := strings.Repeat(pipelineGET("42"), 8)
	// transportConn supplies 100 groups. The first lookup uses the full
	// parser, then seven replies share a write before the next group.
	got := testing.AllocsPerRun(10, func() {
		c := &transportConn{request: input}
		ctx, cancel := context.WithCancel(context.Background())
		s := &Server{Handler: m}
		s.serveConn(ctx, &connection{Conn: c, cancel: cancel})
		if c.writes != 101 {
			t.Fatalf("got %d writes, want 101", c.writes)
		}
	}) / 800
	t.Logf("%.3f allocations per pipelined lookup", got)
	if got > 1.10 {
		t.Fatalf("got %.3f allocations per pipelined lookup, budget 1.10", got)
	}
}

func TestMonitoredLifecycleAllocationBudget(t *testing.T) {
	const requests = 1024
	h := observe.New(observe.Options{}).HTTP(replayHandler(nil))
	got := testing.AllocsPerRun(10, func() { replay(t, h, requests) }) / requests
	t.Logf("%.3f allocations per monitored request", got)
	if got > 6.15 {
		t.Fatalf("got %.3f allocations per monitored request, budget 6.15", got)
	}
}

func TestMonitoredLookupAllocationBudget(t *testing.T) {
	const requests = 1024
	h, _ := monitoredLookup()
	got := testing.AllocsPerRun(10, func() { replay(t, h, requests) }) / requests
	t.Logf("%.3f allocations per monitored lookup", got)
	if got > 3.15 {
		t.Fatalf("got %.3f allocations per monitored lookup, budget 3.15", got)
	}
}

func TestPublicSingleExchangeAllocationBudget(t *testing.T) {
	s := publicReplayServer()
	got := testing.AllocsPerRun(200, func() { replayServer(t, s, 1) })
	t.Logf("%.2f allocations per public exchange", got)
	if got > 24 {
		t.Fatalf("got %.2f allocations per exchange, budget 24", got)
	}
}

func TestPublicHandoffAllocationBudget(t *testing.T) {
	const input = "POST /api HTTP/1.1\r\nHost: example.test\r\nContent-Length: 3\r\n\r\nabc"
	s := handoffServer()
	want, dst := []byte(input), make([]byte, len(input))
	got := testing.AllocsPerRun(200, func() { replayHandoff(t, s, input, want, dst) })
	t.Logf("%.2f allocations per short handoff", got)
	if got > 13 {
		t.Fatalf("got %.2f allocations per short handoff, budget 13", got)
	}
}

func TestNativeLookupAllocationBudget(t *testing.T) {
	const requests = 1024
	h, mux := monitoredLookup()
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close()
	got := testing.AllocsPerRun(10, func() { replayServer(t, s, requests) }) / requests
	t.Logf("%.3f allocations per native lookup", got)
	if got > 2.14 {
		t.Fatalf("got %.3f allocations per native lookup, budget 2.14", got)
	}
}

func TestNativeBareLookupAllocationBudget(t *testing.T) {
	const requests = 1024
	_, mux := monitoredLookup()
	s := NewNative(&http.Server{Handler: mux}, mux)
	s.native.Close()
	got := testing.AllocsPerRun(10, func() { replayServer(t, s, requests) }) / requests
	t.Logf("%.3f allocations per bare native lookup", got)
	if got > 2.15 {
		t.Fatalf("got %.3f allocations per bare native lookup, budget 2.15", got)
	}
}

// A literal endpoint still runs its callback for every request. The route
// string belongs to the router, so its bytes can outlive any input buffer.
type catalogConn struct{ replayConn }

func (c *catalogConn) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	c.left--
	return copy(p, "GET /catalog HTTP/1.1\r\nHost: example.test\r\n\r\n"), nil
}

func TestNativeLiteralAllocationBudget(t *testing.T) {
	const requests = 1024
	calls := 0
	type item struct {
		ID string `json:"id"`
	}
	route := respond.NewLookup("/catalog", func(ctx context.Context, id string) (item, error) {
		calls++
		if id != "" || observe.RequestID(ctx) == "" {
			t.Fatal("invalid literal dispatch")
		}
		if calls%2 == 0 {
			return item{"42"}, nil
		}
		return item{"73"}, nil
	}, nil)
	mux := http.NewServeMux()
	mux.Handle(route.Pattern, route)
	var index respond.LookupIndex
	index.Add(route)
	policy := security.Policy{AllowedHosts: []string{"example.test"}}
	h := observe.New(observe.Options{}).HTTP(policy.Wrap(respond.LookupMux{ServeMux: mux, Index: &index}))
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close()
	got := testing.AllocsPerRun(10, func() {
		calls = 0
		wire := &catalogConn{replayConn{left: requests}}
		ctx, cancel := context.WithCancel(context.Background())
		s.serveConn(ctx, &connection{Conn: wire, cancel: cancel})
		if wire.bad || wire.replies != requests || calls != requests {
			t.Fatal("invalid catalog replay")
		}
	}) / requests
	t.Logf("%.3f allocations per literal lookup", got)
	if got > 0.13 {
		t.Fatalf("got %.3f allocations per literal lookup, budget 0.13", got)
	}
}

// Sample live heap, not bytes allocated. Run in isolation because HeapAlloc
// includes the whole process. Treat the deltas as diagnostics, not a budget.
func TestNativeTargetRetention(t *testing.T) {
	const count = 8192
	cases := longQueryTargets()
	for _, clone := range []bool{false, true} {
		kept := make([]string, 0, count)
		s := targetServer(func(_ context.Context, id string) {
			if clone {
				id = strings.Clone(id)
			}
			kept = append(kept, id)
		})
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		replayTargets(t, s, cases, count)
		runtime.GC()
		runtime.ReadMemStats(&after)
		if len(kept) != count {
			t.Fatalf("retained %d of %d IDs", len(kept), count)
		}
		for i, id := range kept {
			if id != cases[i%len(cases)].id {
				t.Fatalf("ID changed after connection close at %d", i)
			}
		}
		live := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		t.Logf("clone=%t: %d IDs, %d live bytes, %.1f B/ID", clone, count, live, float64(live)/count)
		runtime.KeepAlive(s)
	}
	runtime.KeepAlive(cases)
}

// Report fractional counts including connection setup and scope/ID refills.
// A benchmem display of 0 allocs/op can still include periodic allocations.
func TestNativeTargetsAllocationBudget(t *testing.T) {
	const requests = 4096
	for _, tc := range targetProfiles {
		t.Run(tc.name, func(t *testing.T) {
			cases := targetSet(tc.n, tc.query)
			s := targetServer(nil)
			got := testing.AllocsPerRun(8, func() { replayTargets(t, s, cases, requests) }) / requests
			t.Logf("%.4f allocations per request", got)
			if got > 2.10 {
				t.Fatalf("got %.4f allocations per request, budget 2.10", got)
			}
		})
	}
}
