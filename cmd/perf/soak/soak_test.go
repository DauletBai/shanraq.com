package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSchedule(t *testing.T) {
	cfg := config{Rate: 20000, Workers: 128, Windows: 60, Mixed: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []config{
		{Rate: 1, Workers: 1, Windows: 1, Burst: true, Mixed: true},
		{Rate: 1, Workers: 1, Windows: 1, Burst: true, JSON: true},
		{Rate: 1, Workers: 1, Windows: 1, Burst: true, Text: true},
		{Rate: 1, Workers: 1, Windows: 1, ServerMemoryMiB: -1},
		{Rate: 1, Workers: 1, Windows: 1, ServerMemoryMiB: 20, Protocol: "h2"},
		{Rate: 1, Workers: 1, Windows: 1, Mixed: true, Text: true},
		{Rate: 1, Workers: 1, Windows: 1, Mixed: true, JSON: true},
		{Rate: 1, Workers: 1, Windows: 1, Text: true, JSON: true},
		{Rate: 1, Workers: 2, Windows: 1}, {Rate: 1, Windows: 1},
		{Rate: 300, Workers: 257, Windows: 1}, {Rate: 100001, Workers: 1, Windows: 1},
		{Rate: 1, Workers: 1}, {Rate: 1, Workers: 1, Windows: 721},
	} {
		if bad.validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if cfg.due(100000) != interval || cfg.due(1) != 50*time.Microsecond {
		t.Fatal("schedule drift")
	}
	for i := 0; i < 100000; i += 16 {
		n := 0
		for j := range 16 {
			if cfg.large(i + j) {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("group %d had %d large responses", i/16, n)
		}
	}
}

func TestBurstPhases(t *testing.T) {
	cfg := config{Workers: 1, Rate: 1, Windows: 1, Burst: true}
	if err := cfg.validate(); err != nil || !cfg.phase(true).Text || cfg.phase(false).Text {
		t.Fatal("expected text warmup followed by small responses", err)
	}
	text := config{Text: true}
	if !text.phase(true).Text || !text.phase(false).Text {
		t.Fatal("ordinary text workload changed between phases")
	}
}

func TestBufferedJSON(t *testing.T) {
	cfg := config{Workers: 1, Rate: 1, Windows: 1, BufferedJSON: true}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []config{{JSON: true}, {Mixed: true}, {Text: true}, {Burst: true}, {Protocol: "h2"}} {
		bad.Workers, bad.Rate, bad.Windows, bad.BufferedJSON = 1, 1, 1, true
		if bad.validate() == nil {
			t.Fatalf("accepted incompatible workload %+v", bad)
		}
	}
	s := httptest.NewServer(bufferedHandler())
	defer s.Close()
	conn, err := net.DialTimeout("tcp", s.Listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	c := client{Conn: conn, reader: bufio.NewReader(conn), buf: make([]byte, bufferedSize)}
	if err := cfg.request(t.Context(), c, 0); err != nil {
		t.Fatal(err)
	}
}

func TestJSONTransfers(t *testing.T) {
	h := itemHandler()
	for _, it := range items {
		req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(it.request)))
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || !bytes.Equal(w.Body.Bytes(), it.body) {
			t.Fatalf("unexpected response for %s: %d %q", req.URL, w.Code, w.Body)
		}
	}
}

func TestWindowAttribution(t *testing.T) {
	cfg := config{Rate: 1000, Workers: 16, Mixed: true}
	b := &batch{start: time.Unix(12345, 0), slots: []transfer{
		{time.Millisecond, 3 * time.Millisecond},
		{maxLag, 0},
		{0, 100 * time.Microsecond},
		{0, 150 * time.Microsecond},
	}}
	after := snapshot{Cycles: 4, Allocated: 90, Objects: 14, Pause: time.Millisecond, At: b.start.Add(interval).UnixNano(),
		Ends: []int64{b.start.Add(5 * time.Millisecond).UnixNano(), b.start.Add(2 * time.Millisecond).UnixNano(), b.start.Add(-time.Second).UnixNano()}}
	w := cfg.summarize(b, snapshot{Cycles: 2, Allocated: 20, Objects: 5}, after)
	if w.AllocatedObjects != 9 {
		t.Fatalf("unexpected object delta %d", w.AllocatedObjects)
	}
	if w.Verified != 3 || w.Missed != 1 || w.Large != 1 || w.Total.Max != 4000 || w.Lag.Max != 1000 || w.WorstLagUS != 10000 ||
		w.RTT.P50 != 150 || w.SmallRTT.Max != 150 || w.LargeRTT.Max != 3000 || w.Slow != 1 || w.SlowWithGCEnd != 1 || w.WithGCEnd != 2 ||
		!w.MaxRTTWithGCEnd || w.MaxRTTStartUS != 1000 || w.GC != 2 || w.PauseUS != 1000 || w.AllocatedBytes != 70 || w.HistoryTruncated {
		t.Fatalf("%+v", w)
	}
	b.slots = b.slots[1:2]
	after.Ends = after.Ends[:1]
	w = cfg.summarize(b, snapshot{}, after)
	if !w.HistoryTruncated || w.Verified != 0 || w.Missed != 1 || w.RTT != (latency{}) {
		t.Fatalf("%+v", w)
	}
}

func TestNearestRank(t *testing.T) {
	values := make([]time.Duration, 1000)
	for i := range values {
		values[i] = time.Duration(1000-i) * time.Microsecond
	}
	if got := quantiles(values); got != (latency{500, 950, 990, 999, 1000, 0}) {
		t.Fatal(got)
	}
}

func TestMissedSlotsAreNotSent(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	cfg := config{Rate: 1000, Workers: 1}
	b := &batch{start: time.Now().Add(-time.Second), slots: make([]transfer, 3), tails: make([]tailStats, 1)}
	if err := cfg.send(t.Context(), &client{Conn: conn}, 0, b); err != nil {
		t.Fatal(err)
	}
	if w := cfg.summarize(b, snapshot{}, snapshot{}); w.Missed != 3 {
		t.Fatal(w)
	}
}

func TestResponseChecks(t *testing.T) {
	for _, tc := range []struct {
		status, data string
		valid        bool
	}{
		{"200 OK", string(expected[:128]), true}, {"503 Busy", string(expected[:128]), false},
		{"200 OK", string(bytes.Repeat([]byte("z"), 128)), false}, {"200 OK", "short", false},
	} {
		conn, peer := net.Pipe()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		go func() {
			defer peer.Close()
			rd := bufio.NewReader(peer)
			for {
				line, err := rd.ReadString('\n')
				if err != nil {
					return
				}
				if line == "\r\n" {
					break
				}
			}
			peer.Write([]byte("HTTP/1.1 " + tc.status + "\r\nContent-Length: 128\r\n\r\n" + tc.data))
		}()
		c := client{Conn: conn, reader: bufio.NewReader(conn), buf: make([]byte, largeSize)}
		err := (config{Workers: 1}).request(t.Context(), c, 0)
		conn.Close()
		if (err == nil) != tc.valid {
			t.Fatalf("unexpected result %v", err)
		}
	}
}

func TestCancellationAndReport(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := config{Rate: 1, Workers: 1, Windows: 1}
	if err := cfg.measure(ctx, "127.0.0.1:0", nil, &report{}); err == nil {
		t.Fatal("ignored cancellation")
	}
	path := filepath.Join(t.TempDir(), "report.json")
	if err := save(path, report{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	var got report
	if err != nil || json.Unmarshal(data, &got) != nil || got.Config != cfg {
		t.Fatalf("invalid report %s: %v", data, err)
	}
}

func TestReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soak.json")
	r := report{
		Config: config{Workers: 1, Rate: 1, Windows: 3, Burst: true, ServerMemoryMiB: 20},
		Warmup: window{Verified: 5, Total: latency{P99: 900}, LiveBytes: 10 << 20, GC: 70},
		Windows: []window{
			{Verified: 5, Total: latency{P99: 100}, RTT: latency{Max: 80}, GC: 2},
			{Missed: 5, LiveBytes: 3 << 20, GC: 4},
			{Verified: 4, Missed: 1, Total: latency{P99: 200}, RTT: latency{Max: 150}},
		},
	}
	var out bytes.Buffer
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if err := replay(path, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"9 verified, 6 missed", "scheduled p99 150.0", "window 3",
		"GOMEMLIMIT 20 MiB", "warmup live heap 10.00 MiB", "Largest sampled live heap 3.00 MiB, 6 completed GC cycles"} {
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Fatal(out.String())
		}
	}
	r.Windows[0].Missed++
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if err := replay(path, &out); err == nil {
		t.Fatal("accepted inconsistent counts")
	}
}

func TestHandshakeReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tls.json")
	r := report{
		Config:     config{Workers: 3, Rate: 3, Windows: 1},
		Edge:       &edgeInfo{Upstream: "keep-alive"},
		Handshakes: &handshakes{Cache: true, Resumed: 2, ResumedUS: latency{P50: 430}},
		Warmup:     window{UpstreamDials: 13},
		Windows:    []window{{Verified: 15, UpstreamDials: 4}},
	}
	var out bytes.Buffer
	check := func(valid bool) {
		t.Helper()
		out.Reset()
		if err := save(path, r); err != nil {
			t.Fatal(err)
		}
		if err := replay(path, &out); (err == nil) != valid {
			t.Fatalf("expected valid=%v, got %v", valid, err)
		}
	}
	check(true)
	if bytes.Contains(out.Bytes(), []byte("Full TLS median")) || !bytes.Contains(out.Bytes(), []byte("Resumed TLS median 430.0")) || !bytes.Contains(out.Bytes(), []byte("4 new connections")) {
		t.Fatal(out.String())
	}
	r.Handshakes.Cache = false
	check(false)
	r.Handshakes.Cache = true
	r.Handshakes.Full = 1
	check(false)
	r.Handshakes.Resumed = 1
	check(true)
	r.Edge = nil
	check(false)
}

func TestMultiplexedReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h2.json")
	r := report{
		Config:     config{Protocol: "h2", Connections: 2, Workers: 8, Rate: 1000, Windows: 1},
		Edge:       &edgeInfo{},
		Handshakes: &handshakes{Cache: true, Resumed: 1},
		Windows:    []window{{Verified: 5000, PeakPerConn: 3}},
	}
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := replay(path, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HTTP/2 via TLS", "connections=2, workers=8", "Peak concurrent handlers on one connection: 3"} {
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	r.Handshakes.Resumed = 7
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if err := replay(path, &out); err == nil {
		t.Fatal("accepted a handshake for each worker sharing a socket")
	}
	r.Handshakes.Resumed = 1
	r.Edge.Backend = "direct"
	r.Windows[0].UpstreamDials = 1
	if err := save(path, r); err != nil {
		t.Fatal(err)
	}
	if err := replay(path, &out); err == nil {
		t.Fatal("accepted an upstream dial on a direct connection")
	}
}
