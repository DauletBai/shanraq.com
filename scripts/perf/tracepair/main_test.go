package main

import (
	"encoding/csv"
	"os"
	"runtime"
	rt "runtime/trace"
	"strings"
	"testing"

	"golang.org/x/exp/trace"
)

func TestWaitClips(t *testing.T) {
	spans := []span{{1, 4}, {7, 10}, {12, 20}}
	for _, tc := range []struct{ from, to, want int64 }{{0, 21, 14}, {2, 16, 9}, {4, 7, 0}, {8, 9, 1}, {20, 21, 0}, {10, 10, 0}} {
		if got := wait(spans, tc.from, tc.to); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}

func fixture() (*recording, *recording) {
	c := &recording{ports: map[string][]marker{"1001": {
		{10, "begin", 1}, {19, "sent", 1}, {22, "read", 1}, {28, "end", 1},
		{30, "begin", 1}, {35, "sent", 1}, {48, "read", 1}, {50, "end", 1},
	}}, ready: map[trace.GoID][]span{1: {{6, 13}, {21, 31}}}, pauses: []span{{8, 12}, {43, 46}}}
	s := &recording{ports: map[string][]marker{"1001": {
		{14, "read", 2}, {20, "write", 2}, {32, "sent", 2},
		{40, "read", 2}, {44, "write", 2}, {45, "sent", 2},
	}}, ready: map[trace.GoID][]span{2: {{1, 11}, {16, 23}}}, assists: map[trace.GoID][]span{2: {{15, 17}}}}
	return c, s
}

func TestMatch(t *testing.T) {
	c, s := fixture()
	rows, err := match(c, s, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	// The peer reads may precede the return from the corresponding Write.
	a := rows[1]
	if a.seq != 1 || a.clientReady != 10 || a.serverReady != 5 || a.clientPause != 2 || a.serverAssist != 2 || a.serverWrite != 12 || a.handler != 6 || a.elapsed != 18 || rows[0].seq != 2 || rows[0].clientPause != 3 {
		t.Fatalf("%+v", rows)
	}
	for _, r := range rows {
		if r.toRead+r.handler+r.writeToRead+r.clientFinish != r.elapsed {
			t.Fatal("incomplete timeline")
		}
	}
}

func TestRejectInvalidPairs(t *testing.T) {
	c, s := fixture()
	if _, err := match(c, s, 2, 2); err == nil {
		t.Error("accepted wrong concurrency")
	}
	for _, modify := range []func([]marker){
		func(m []marker) { m[0].at = 9 },
		func(m []marker) { m[1].at = 23 },
		func(m []marker) { m[2].phase = "read" },
		func(m []marker) { m[3].gid = 11 },
		func(m []marker) { m[3].at = 31 },
	} {
		c, s := fixture()
		modify(s.ports["1001"])
		if _, err := match(c, s, 1, 2); err == nil {
			t.Error("accepted invalid sequence")
		}
	}
	delete(s.ports, "1001")
	if _, err := match(c, s, 1, 2); err == nil {
		t.Error("accepted missing socket")
	}
}

func TestSummaryUsesSameSlowestRequests(t *testing.T) {
	rows := make([]sample, 101)
	rows[0] = sample{elapsed: 8000, toRead: 5000, handler: 3000}
	rows[1] = sample{elapsed: 4000, writeToRead: 3000, clientFinish: 1000}
	rows[0].clientAssist, rows[0].clientPause = 800, 100
	rows[1].clientAssist, rows[1].serverPause = 300, 200
	rows[2].serverAssist = 400
	var out strings.Builder
	summarize(&out, rows)
	if !strings.Contains(out.String(), "(2/101)") || !strings.Contains(out.String(), "total 6.00 = to server read 2.50 + read to write 1.50 + to client read 1.50 + validation 0.50") {
		t.Error(out.String())
	}
	for _, want := range []string{
		"(slowest, n=2) client assist=2 STW=1, server before write assist=0 STW=1",
		"(remaining, n=99) client assist=0 STW=0, server before write assist=1 STW=0",
	} {
		if !strings.Contains(out.String(), want) {
			t.Error(out.String())
		}
	}
}

func TestRejectMissingRequest(t *testing.T) {
	c, s := fixture()
	c.ports["1001"] = c.ports["1001"][:4]
	if _, err := match(c, s, 1, 2); err == nil {
		t.Fatal("accepted truncated client trace")
	}
}

// Exercise the reader against the installed runtime, including clock sync.
// Recorded traces must remain readable when the benchmark toolchain changes.
func TestRuntimeMarkers(t *testing.T) {
	if rt.IsEnabled() {
		t.Skip("a process trace is already active")
	}
	file, err := os.CreateTemp(t.TempDir(), "runtime-*.trace")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(file); err != nil {
		file.Close()
		t.Fatal(err)
	}
	rt.Log(t.Context(), "begin", "1234")
	runtime.Gosched()
	rt.Log(t.Context(), "end", "1234")
	rt.Stop()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	rec, err := read(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	m := rec.ports["1234"]
	if len(m) != 2 || !ordered(m, "begin", "end") || m[0].at <= 0 {
		t.Fatalf("unexpected runtime markers %+v", m)
	}
	if len(rec.afterYield[m[0].gid]) == 0 {
		t.Fatal("missing runtime.Gosched transition")
	}
	if err := os.Truncate(file.Name(), 16); err != nil {
		t.Fatal(err)
	}
	if _, err := read(file.Name()); err == nil {
		t.Error("accepted truncated trace header")
	}
}

func TestWaitReason(t *testing.T) {
	rec := newRecording()
	starts := make(map[trace.GoID]stateStart)
	rec.transition(starts, 1, trace.GoUndetermined, trace.GoWaiting, "", 1)
	rec.transition(starts, 2, trace.GoRunning, trace.GoWaiting, "network", 2)
	rec.transition(starts, 1, trace.GoWaiting, trace.GoRunnable, "", 3)
	rec.transition(starts, 2, trace.GoWaiting, trace.GoRunnable, "", 4)
	rec.transition(starts, 2, trace.GoRunnable, trace.GoRunning, "", 10)
	rec.transition(starts, 1, trace.GoRunnable, trace.GoRunning, "", 11)
	rec.transition(starts, 2, trace.GoRunning, trace.GoRunnable, "runtime.Gosched", 12)
	rec.transition(starts, 2, trace.GoRunnable, trace.GoRunning, "", 16)
	rec.transition(starts, 2, trace.GoRunning, trace.GoWaiting, "chan receive", 18)
	rec.transition(starts, 2, trace.GoWaiting, trace.GoRunnable, "", 20)
	rec.transition(starts, 2, trace.GoRunnable, trace.GoRunning, "", 26)
	if wait(rec.initialWait[1], 0, 30) != 2 || len(rec.afterNetwork[1]) != 0 || wait(rec.ready[1], 0, 30) != 8 {
		t.Fatal("waiting before the trace must not be attributed to the network")
	}
	if wait(rec.network[2], 0, 30) != 2 || wait(rec.afterNetwork[2], 0, 30) != 6 || wait(rec.afterYield[2], 0, 30) != 4 || wait(rec.ready[2], 0, 30) != 16 || len(starts) != 0 {
		t.Fatalf("incorrect attribution %+v", rec)
	}
}

func TestWaitPhasesAndCSV(t *testing.T) {
	c, s := fixture()
	s.network = map[trace.GoID][]span{2: {{8, 11}}}
	s.afterNetwork = map[trace.GoID][]span{2: {{11, 12}}}
	s.afterYield = map[trace.GoID][]span{2: {{12, 13}}}
	s.ready[2] = []span{{11, 12}, {12, 13}, {13, 15}, {17, 19}}
	c.network = map[trace.GoID][]span{1: {{18, 21}}}
	c.afterNetwork = map[trace.GoID][]span{1: {{21, 24}}}
	rows, err := match(c, s, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	a := rows[1]
	if a.serverNetwork != 1 || a.serverWake != 1 || a.serverYield != 1 || a.serverOtherReady != 1 || a.serverReady != 6 || a.clientNetwork != 2 || a.clientWake != 1 {
		t.Fatalf("wrong phase clipping %+v", a)
	}
	var out strings.Builder
	if err := writeCSV(&out, rows); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(out.String())).ReadAll()
	if err != nil || len(records) != 3 || len(records[0]) != 23 || records[0][18] != "server_runnable_after_yield_us" || records[2][18] != "0.001" || records[2][19] != "0.002" {
		t.Fatalf("CSV %v %v", records, err)
	}
}
