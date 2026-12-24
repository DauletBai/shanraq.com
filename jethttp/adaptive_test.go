package jethttp_test

import (
	"bufio"
	"context"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/jethttp"
	"shanraq.com/postgres"
)

func TestAdaptiveLimit(t *testing.T) {
	for _, c := range [][3]int{{0, 2, 1}, {2, 1, 1}, {1, 4, 0}, {1, 4, -1}} {
		if _, err := jethttp.NewAdaptiveLimit(c[0], c[1], time.Duration(c[2])); err == nil {
			t.Fatalf("accepted %v", c)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		g, err := jethttp.NewAdaptiveLimit(1, 4, 10*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if g.Middleware(nil) != nil {
			t.Fatal("nil action accepted")
		}
		var delay time.Duration
		var status int
		handle := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(delay)
			return jethttp.Reply{Status: status}
		})
		window := func(code int, d time.Duration, want int) {
			t.Helper()
			status, delay = code, d
			for i := 0; i < 8; i++ {
				handle(t.Context(), jethttp.Input{})
				time.Sleep(15 * time.Millisecond)
			}
			if got := g.Stats(); got.Limit != want || got.Active != 0 {
				t.Fatal(got)
			}
		}
		window(400, 11*time.Millisecond, 4)
		window(200, 11*time.Millisecond, 3)
		window(503, 0, 2)
		window(503, 0, 1)
		window(503, 0, 1)
		window(200, time.Millisecond, 2)
		window(200, time.Millisecond, 2) // no pressure to grow
		if got := g.Stats(); got.Decreases != 3 || got.Increases != 1 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveDeadlineAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(1, 2, time.Second)
		late := g.Middleware(func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
			<-ctx.Done()
			return jethttp.Reply{Status: 200}
		})
		for i := 0; i < 8; i++ {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			late(ctx, jethttp.Input{})
			cancel()
		}
		if got := g.Stats(); got.Limit != 1 || got.Active != 0 {
			t.Fatal(got)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		crash := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { panic("action") })
		if crash(ctx, jethttp.Input{}).Status != 503 {
			t.Fatal("canceled work")
		}
		func() {
			defer func() {
				if recover() != "action" {
					t.Fatal("lost panic")
				}
			}()
			crash(t.Context(), jethttp.Input{})
		}()
		if got := g.Stats(); got.Active != 0 || got.Admitted != 9 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveHTTP(t *testing.T) {
	g, _ := jethttp.NewAdaptiveLimit(1, 1, time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	h := g.Middleware(func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return jethttp.JSON(200, true)
	})
	_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true}, h)
	first := dial(t, addr)
	write(t, first, get)
	wait(t, entered)
	second := dial(t, addr)
	write(t, second, get)
	resp, body := read(t, bufio.NewReader(second), "GET", 503)
	if !resp.Close || resp.Header.Get("Retry-After") != "1" || body != `{"error":"busy"}` {
		t.Fatal(resp, body)
	}
	close(release)
	read(t, bufio.NewReader(first), "GET", 200)
	if got := g.Stats(); got.Active != 0 || got.Admitted != 1 || got.Rejected != 1 {
		t.Fatal(got)
	}
}

func TestAdaptiveAllocationBudget(t *testing.T) {
	g, _ := jethttp.NewAdaptiveLimit(1, 8, time.Second)
	h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 204} })
	ctx := t.Context()
	if n := testing.AllocsPerRun(1000, func() { h(ctx, jethttp.Input{}) }); n != 0 {
		t.Fatalf("admission allocated %v per call", n)
	}
}

func TestAdaptivePressureAndOldCompletions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(2, 16, time.Second)
		release := make(chan struct{})
		slow := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-release
			return jethttp.Reply{Status: 503}
		})
		for range 16 {
			go slow(t.Context(), jethttp.Input{})
		}
		synctest.Wait()
		if got := g.Stats(); got.Active != 16 {
			t.Fatal(got)
		}
		if reply := slow(t.Context(), jethttp.Input{}); reply.RetryAfterSeconds != 1 {
			t.Fatal(reply)
		}
		close(release)
		synctest.Wait()
		// Eight consecutive failures at saturation halve the budget. The
		// other eight belong to the previous generation and only free slots.
		if got := g.Stats(); got.Limit != 8 || got.Active != 0 || got.Decreases != 1 || got.Rejected != 1 {
			t.Fatal(got)
		}
		for i := 1; i <= 8; i++ {
			time.Sleep(16 * time.Millisecond)
			slow(t.Context(), jethttp.Input{})
			if got := g.Stats(); got.Limit != 8 && i < 8 {
				t.Fatalf("early cut after %d samples: %+v", i, got)
			}
		}
		if got := g.Stats(); got.Limit != 6 || got.Decreases != 2 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveIdleAndNeutralBand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(1, 4, time.Second)
		send := func(status, n int) {
			h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
				return jethttp.Reply{Status: status}
			})
			for range n {
				h(t.Context(), jethttp.Input{})
			}
		}
		send(503, 7)
		time.Sleep(2 * time.Second)
		send(503, 1)
		send(200, 6)
		time.Sleep(110 * time.Millisecond)
		send(200, 1)
		if got := g.Stats(); got.Limit != 4 || got.Decreases != 0 {
			t.Fatal(got)
		}
		send(503, 2)
		time.Sleep(101 * time.Millisecond)
		send(200, 8)
		if got := g.Stats(); got.Limit != 3 || got.Decreases != 1 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveDatabaseGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(1, 2, time.Second)
		db, _ := postgres.NewGate(2, 0, 0)
		calls := 0
		read := g.Middleware(db.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			calls++
			return jethttp.Reply{Status: 200}
		}))
		ctx := t.Context()
		// Hold both slots with unrelated work. Refusals train the limiter
		// without executing the read or consuming further database capacity.
		err := db.Do(ctx, func() error {
			return db.Do(ctx, func() error {
				for range 8 {
					if got := read(ctx, jethttp.Input{}); got.Status != 503 {
						t.Fatal(got)
					}
					time.Sleep(16 * time.Millisecond)
				}
				return nil
			})
		})
		if err != nil || calls != 0 || g.Stats().Limit != 1 || db.Stats().Rejected != 8 {
			t.Fatal(err, calls, g.Stats(), db.Stats())
		}
		for range 8 {
			if got := read(ctx, jethttp.Input{}); got.Status != 200 {
				t.Fatal(got)
			}
			time.Sleep(8 * time.Millisecond)
		}
		if calls != 8 || g.Stats().Limit != 2 || g.Stats().Rejected != 0 || db.Stats().Active != 0 {
			t.Fatal(calls, g.Stats(), db.Stats())
		}
	})
}

func TestAdaptiveSmallPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(2, 5, 10*time.Millisecond)
		read := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(15 * time.Millisecond)
			return jethttp.Reply{Status: 200}
		})
		for range 8 {
			read(t.Context(), jethttp.Input{})
		}
		if got := g.Stats(); got.Limit != 4 || got.Decreases != 1 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveSingleStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(1, 8, 10*time.Millisecond)
		work := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(25 * time.Millisecond)
			return jethttp.Reply{Status: 200}
		})
		for batch, want := range []int{8, 4} {
			for range 8 {
				go work(t.Context(), jethttp.Input{})
			}
			synctest.Wait()
			time.Sleep(26 * time.Millisecond)
			synctest.Wait()
			if got := g.Stats(); got.Limit != want || got.Active != 0 {
				t.Fatalf("batch %d: %+v", batch, got)
			}
		}
	})
}

func TestAdaptiveRecoveryRequiresCleanDemand(t *testing.T) {
	for _, scenario := range []string{"recover", "no refusals", "slow", "downstream busy", "idle"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g, _ := jethttp.NewAdaptiveLimit(1, 3, 10*time.Millisecond)
				ctx := t.Context()
				in := jethttp.Input{}
				fail := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
					return jethttp.Reply{Status: 503}
				})
				for range 16 {
					fail(ctx, in)
					time.Sleep(16 * time.Millisecond)
				}
				if g.Stats().Limit != 1 {
					t.Fatal(g.Stats())
				}
				healthy := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
					time.Sleep(4 * time.Millisecond)
					return jethttp.Reply{Status: 200}
				})
				batch := func(n int, reject bool) {
					t.Helper()
					for range n {
						go healthy(ctx, in)
					}
					synctest.Wait()
					if reject && fail(ctx, in).RetryAfterSeconds != 1 {
						t.Fatal("expected local refusal")
					}
					time.Sleep(5 * time.Millisecond)
					synctest.Wait()
				}
				// Even with refusals, the first increase needs 50 ms.
				for range 10 {
					batch(1, true)
				}
				if g.Stats().Limit != 1 {
					t.Fatal(g.Stats())
				}
				batch(1, true)
				if g.Stats().Limit != 2 {
					t.Fatal(g.Stats())
				}
				if scenario == "idle" {
					time.Sleep(2 * time.Second)
				}
				batch(2, false)
				switch scenario {
				case "slow":
					g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
						time.Sleep(11 * time.Millisecond)
						return jethttp.Reply{Status: 200}
					})(ctx, in)
				case "downstream busy":
					fail(ctx, in)
				}
				for range 3 {
					batch(2, scenario != "no refusals")
				}
				want := 2
				if scenario == "recover" {
					want = 3
				}
				if got := g.Stats(); got.Limit != want || got.Active != 0 {
					t.Fatal(got)
				}
			})
		})
	}
}

// A saturated dependency must not consume another route group's budget.
func TestAdaptiveIndependentBudgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads, _ := jethttp.NewAdaptiveLimit(1, 8, 10*time.Millisecond)
		writes, _ := jethttp.NewAdaptiveLimit(1, 2, 10*time.Millisecond)
		release := make(chan struct{})
		read := reads.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-release
			return jethttp.Reply{Status: 503}
		})
		write := writes.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			return jethttp.Reply{Status: 204}
		})
		ctx := t.Context()
		in := jethttp.Input{}
		for range 8 {
			go read(ctx, in)
		}
		synctest.Wait()
		if read(ctx, in).RetryAfterSeconds != 1 || write(ctx, in).Status != 204 {
			t.Fatal("unexpected admission")
		}
		close(release)
		synctest.Wait()
		if got := reads.Stats(); got.Active != 0 || got.Limit != 4 || got.Rejected != 1 {
			t.Fatal(got)
		}
		if got := writes.Stats(); got != (jethttp.AdaptiveStats{Limit: 2, Admitted: 1}) {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveRecoveryNeedsTwoBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, in := t.Context(), jethttp.Input{}
		g, _ := jethttp.NewAdaptiveLimit(1, 8, 10*time.Millisecond)
		busy := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 503} })
		for range 8 {
			busy(ctx, in)
			time.Sleep(16 * time.Millisecond)
		}
		if g.Stats().Limit != 6 {
			t.Fatal(g.Stats())
		}
		work := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(time.Millisecond)
			return jethttp.Reply{Status: 200}
		})
		batch := func(n int) {
			for range n {
				go work(ctx, in)
			}
			synctest.Wait()
			time.Sleep(2 * time.Millisecond)
			synctest.Wait()
		}
		batch(6)
		time.Sleep(50 * time.Millisecond)
		batch(2)
		if g.Stats().Limit != 7 {
			t.Fatal(g.Stats())
		}
		batch(6)
		time.Sleep(10 * time.Millisecond)
		for range 7 {
			go work(ctx, in)
		}
		synctest.Wait()
		if busy(ctx, in).RetryAfterSeconds != 1 {
			t.Fatal("missing refusal")
		}
		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if g.Stats().Limit != 7 {
			t.Fatal("grew with only 13 samples", g.Stats())
		}
		work(ctx, in)
		if g.Stats().Limit != 8 {
			t.Fatal("did not grow at 14 samples", g.Stats())
		}
	})
}

// The first four completions are healthy. Four actions then stall together
// beyond the 100 ms boundary. Their shared pause cannot prove sustained load.
func TestAdaptiveSingleDelayedBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimit(1, 4, 10*time.Millisecond)
		ctx, in := t.Context(), jethttp.Input{}
		ok := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 200} })
		for range 4 {
			ok(ctx, in)
		}
		paused := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(101 * time.Millisecond)
			return jethttp.Reply{Status: 200}
		})
		for range 4 {
			go paused(ctx, in)
		}
		synctest.Wait()
		if ok(ctx, in).RetryAfterSeconds != 1 {
			t.Fatal("ceiling bypassed")
		}
		time.Sleep(102 * time.Millisecond)
		synctest.Wait()
		// All four immediate follow-up calls must fit. A premature
		// cut to three would refuse one despite the stall being over.
		normal := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(time.Millisecond)
			return jethttp.Reply{Status: 200}
		})
		for range 4 {
			go normal(ctx, in)
		}
		synctest.Wait()
		got := g.Stats()
		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if got.Active != 4 || got.Rejected != 1 {
			t.Fatalf("follow-up batch: active=%d rejected=%d limit=%d", got.Active, got.Rejected, got.Limit)
		}
		if got := g.Stats(); got.Limit != 4 || got.Decreases != 0 || got.RejectedAtMax != 1 || got.Active != 0 {
			t.Fatal(got)
		}
		// Start a new window. Independent slow actions must still reduce capacity.
		time.Sleep(2 * time.Second)
		for range 8 {
			paused(ctx, in)
		}
		if got := g.Stats(); got.Limit != 3 || got.Decreases != 1 {
			t.Fatal(got)
		}
		for range 3 {
			go paused(ctx, in)
		}
		synctest.Wait()
		if ok(ctx, in).RetryAfterSeconds != 1 {
			t.Fatal("reduced limit bypassed")
		}
		time.Sleep(102 * time.Millisecond)
		synctest.Wait()
		if got := g.Stats(); got.Rejected != 2 || got.RejectedAtMax != 1 || got.Active != 0 {
			t.Fatal(got)
		}
	})
}

func TestAdaptiveFixedReleaseOnPanic(t *testing.T) {
	g, _ := jethttp.NewAdaptiveLimit(1, 1, time.Millisecond)
	crash := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { panic("sentinel") })
	func() {
		defer func() {
			if recover() != "sentinel" {
				t.Fatal("lost panic")
			}
		}()
		crash(t.Context(), jethttp.Input{})
	}()
	if got := g.Stats(); got.Active != 0 || got.Admitted != 1 || got.Limit != 1 {
		t.Fatal(got)
	}
}
