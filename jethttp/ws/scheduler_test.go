package ws

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestAdaptiveConfig(t *testing.T) {
	cfg := config()
	s, err := New(cfg)
	if err != nil || s.scheduler != nil {
		t.Fatal("unexpected scheduler by default", err)
	}
	cfg.AdaptiveScheduling = true
	s, err = New(cfg)
	if err != nil || s.scheduler == nil || s.scheduler.start.IsZero() {
		t.Fatal("missing adaptive scheduler", err)
	}
	cfg.YieldUpTo = 10
	if _, err := New(cfg); err == nil {
		t.Fatal("accepted conflicting policies")
	}
}

func TestAdaptiveWindows(t *testing.T) {
	// Advance explicitly so CPU changes and skipped windows need no sleep.
	var s replyScheduler
	var readers [11]int64
	s.advance(1, 2)
	for i := range readers[:8] {
		if s.observe(&readers[i], 1) || s.observe(&readers[i], 1) {
			t.Fatal("cold start yielded")
		}
	}
	if s.active != 8 {
		t.Fatal("duplicate votes", s.active)
	}
	s.advance(2, 2)
	if s.observe(&readers[0], 2) || !s.observe(&readers[0], 2) {
		t.Fatal("expected only repeated replies to yield")
	}
	var late int64
	if s.observe(&late, 1) || s.active != 1 {
		t.Fatal("delayed observation changed active count")
	}
	for i := range readers[1:] {
		s.observe(&readers[i+1], 2)
	}
	if s.observe(&readers[0], 2) || s.mode.Load() != -(2+quietWindows) {
		t.Fatal("failed to stop on burst")
	}
	s.advance(3+quietWindows, 2)
	if s.mode.Load() != 0 {
		t.Fatal("saturated window should not enable yielding")
	}
	var decision replyScheduler
	decision.advance(3, 2)
	for _, step := range []struct {
		w               int64
		procs, previous int
		yield           bool
	}{
		{4, 2, 8, true}, {5, 2, 1, false}, {7, 2, 8, false},
		{8, 4, 8, false}, {9, 4, 8, false}, {10, 4, 16, false},
		{11, 2, 8, false}, {12, 2, 10, true}, {13, 2, 11, false},
		{14, 1, 8, false}, {15, 1, 8, true}, {16, 1, 9, false},
		{17, 8, 16, false}, {18, 8, 16, false},
	} {
		decision.active = step.previous
		decision.advance(step.w, step.procs)
		if (decision.mode.Load() == step.w) != step.yield {
			t.Errorf("unexpected scheduling decision at %+v", step)
		}
	}
}

func TestAdaptiveBurst(t *testing.T) {
	var s replyScheduler
	for w := int64(1); w <= 10; w += 1 + quietWindows {
		var wg sync.WaitGroup
		for range 128 {
			wg.Go(func() {
				var last int64
				for range 20 {
					if s.observe(&last, w) {
						t.Error("unexpected yield during saturation")
						return
					}
				}
			})
		}
		wg.Wait()
		if s.mode.Load() != -(w+quietWindows) || s.active <= replyLimit(runtime.GOMAXPROCS(0)) {
			t.Fatal("missing saturation", w)
		}
	}
}

func TestAdaptiveInline(t *testing.T) {
	cfg := config()
	cfg.HandleInline = inlineEcho
	cfg.AdaptiveScheduling = true
	s, dial := start(t, cfg)
	c, r := dial(request, "101")
	if _, err := c.Write(masked(137, "check")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 10, "check")
	s.scheduler.mu.Lock()
	window := s.scheduler.window
	s.scheduler.mu.Unlock()
	if window != 0 {
		t.Fatal("ping voted for scheduling")
	}
	wire := append(masked(129, "first"), masked(129, "second")...)
	wire = append(wire, masked(137, "done")...)
	if _, err := c.Write(wire); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 1, "first")
	expect(t, r, 1, "second")
	expect(t, r, 10, "done")
	if _, err := c.Write(masked(129, "last")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 1, "last")
	if _, err := c.Write(masked(137, "barrier")); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 10, "barrier")
	s.scheduler.mu.Lock()
	defer s.scheduler.mu.Unlock()
	if s.scheduler.active != 1 {
		t.Fatal("expected one active peer", s.scheduler.active)
	}
}

func TestAdaptiveAllocations(t *testing.T) {
	var s replyScheduler
	var last int64
	if n := testing.AllocsPerRun(1000, func() { s.observe(&last, last+1); s.observe(&last, last) }); n != 0 {
		t.Fatalf("scheduler allocated %v times", n)
	}
}

func TestAdaptiveRecovery(t *testing.T) {
	var s replyScheduler
	s.advance(1, 2)
	var peers [128]int64
	for i := range peers {
		s.observe(&peers[i], 1)
	}
	if s.active != 11 {
		t.Fatalf("counted %d readers during saturation", s.active)
	}
	for w := int64(2); w <= 1+quietWindows; w++ {
		for i := range peers[:8] {
			if s.observe(&peers[i], w) {
				t.Fatal("yielding during cooldown")
			}
		}
		if s.window != 1 {
			t.Fatal("resampled during cooldown")
		}
	}
	const next = 2 + quietWindows
	s.advance(next, 2)
	for i := range peers[:8] {
		if s.observe(&peers[i], next) || s.observe(&peers[i], next) {
			t.Fatal("yielding before recovery sample")
		}
	}
	s.advance(next+1, 2)
	if s.observe(&peers[0], next+1) || !s.observe(&peers[0], next+1) {
		t.Fatal("did not resume after recovery")
	}
}

func TestAdaptiveClock(t *testing.T) {
	// Use real window arithmetic without depending on socket timing.
	s := replyScheduler{start: time.Now()}
	p := runtime.GOMAXPROCS(0)
	readers := make([]int64, max(8, replyLimit(p)))
	send := func(offset time.Duration) {
		t.Helper()
		for i := range readers {
			if s.shouldYield(&readers[i], s.start.Add(offset)) {
				t.Fatal("first response yielded")
			}
		}
	}
	send(0)
	send(replyWindow)
	if got, want := s.shouldYield(&readers[0], s.start.Add(2*replyWindow-1)), p <= 2; got != want {
		t.Fatalf("P=%d yielded=%t, want %t", p, got, want)
	}
	send(3 * replyWindow)
	if s.shouldYield(&readers[0], s.start.Add(3*replyWindow+1)) {
		t.Fatal("carried decision across an empty window")
	}
}

func BenchmarkPeerAdaptive(b *testing.B) {
	p, c := echoPeer()
	defer p.cancel()
	p.server.cfg.Handle = nil
	p.server.cfg.HandleInline = inlineEcho
	p.server.scheduler = &replyScheduler{start: time.Now()}
	c.remaining = b.N
	b.ReportAllocs()
	b.ResetTimer()
	p.read(c)
	if c.replies != b.N {
		b.Fatal(c.replies)
	}
}
