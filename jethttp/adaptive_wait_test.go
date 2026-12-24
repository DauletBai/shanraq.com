package jethttp_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/jethttp"
)

func TestAdaptiveWaitBudget(t *testing.T) {
	for _, tc := range [][2]int{{0, 1}, {-1, 1}, {1, 0}, {1, -1}, {1, 11}} {
		if _, err := jethttp.NewAdaptiveLimitWithWait(1, 2, 10*time.Millisecond, tc[0], time.Duration(tc[1])*time.Millisecond); err == nil {
			t.Fatal("accepted", tc)
		}
	}
	g, err := jethttp.NewAdaptiveLimitWithWait(1, 2, time.Millisecond, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 204} })
	ctx := t.Context()
	if n := testing.AllocsPerRun(1000, func() { h(ctx, jethttp.Input{}) }); n != 0 {
		t.Fatalf("uncontended admission allocated %g times", n)
	}
}

func TestAdaptiveWaitFIFO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimitWithWait(1, 1, time.Second, 2, time.Second)
		entered, release := make(chan int, 4), make(chan struct{})
		call := func(id int) jethttp.Reply {
			return g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
				entered <- id
				<-release
				return jethttp.Reply{Status: 200}
			})(t.Context(), jethttp.Input{})
		}
		for i := range 3 {
			go call(i)
			synctest.Wait()
		}
		start := time.Now()
		if r := call(3); r.Status != 503 || r.RetryAfterSeconds != 1 || time.Since(start) != 0 {
			t.Fatal("overflow must fail immediately", r)
		}
		for i := range 3 {
			if s := g.Stats(); s.Waiting != 2-i || s.Active != 1 || len(entered) != 1 || <-entered != i {
				t.Fatal("admission order", i, s)
			}
			release <- struct{}{}
			synctest.Wait()
		}
		if s := g.Stats(); s.AdmittedAfterWait != 2 || s.RejectedAtMax != 1 || s.Active != 0 || s.Waiting != 0 {
			t.Fatal(s)
		}
	})
}

func TestAdaptiveWaitWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimitWithWait(1, 1, time.Second, 1, 3*time.Millisecond)
		ctx, in := t.Context(), jethttp.Input{}
		hold := make(chan struct{})
		h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-hold
			return jethttp.Reply{Status: 200}
		})
		go h(ctx, in)
		synctest.Wait()
		short, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()
		start := time.Now()
		if r := h(short, in); r.Status != 503 || r.RetryAfterSeconds != 0 || time.Since(start) != time.Millisecond {
			t.Fatal("request deadline ignored", r)
		}
		start = time.Now()
		if r := h(ctx, in); r.Status != 503 || r.RetryAfterSeconds != 1 || time.Since(start) != 3*time.Millisecond {
			t.Fatal("wait timeout ignored", r)
		}
		close(hold)
		synctest.Wait()
		if s := g.Stats(); s.Active != 0 || s.Waiting != 0 || s.Admitted != 1 || s.Rejected != 1 || s.RejectedAtMax != 1 {
			t.Fatal(s)
		}
	})
}

func TestAdaptiveWaitInvalidatedOnCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimitWithWait(2, 3, 10*time.Millisecond, 2, 5*time.Millisecond)
		ctx, in := t.Context(), jethttp.Input{}
		fail := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 503} })
		for range 7 {
			fail(ctx, in)
			time.Sleep(16 * time.Millisecond)
		}
		release := make(chan struct{})
		h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-release
			return jethttp.Reply{Status: 503}
		})
		for range 5 {
			go h(ctx, in)
		}
		synctest.Wait()
		if g.Stats().Waiting != 2 {
			t.Fatal(g.Stats())
		}
		release <- struct{}{}
		synctest.Wait()
		start := time.Now()
		r := fail(ctx, in)
		if s := g.Stats(); s.Limit != 2 || s.Waiting != 0 || s.Rejected != 3 || s.RejectedAtMax != 0 || s.AdmittedAfterWait != 0 || r.RetryAfterSeconds != 1 || time.Since(start) != 0 {
			t.Fatal("queued through pressure", s)
		}
		close(release)
		synctest.Wait()
	})
}

func TestAdaptiveBriefSpike(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ms = time.Millisecond
		immediate, _ := jethttp.NewAdaptiveLimit(2, 16, 10*ms)
		wait, _ := jethttp.NewAdaptiveLimitWithWait(2, 16, 10*ms, 4, 3*ms)
		for _, g := range []*jethttp.AdaptiveLimit{immediate, wait} {
			h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
				time.Sleep(6 * ms)
				return jethttp.Reply{Status: 200}
			})
			for range 16 {
				go h(t.Context(), jethttp.Input{})
			}
			time.Sleep(5 * ms)
			for range 4 {
				go h(t.Context(), jethttp.Input{})
			}
			time.Sleep(8 * ms)
			synctest.Wait()
			if s := g.Stats(); s.Active != 0 || s.Waiting != 0 || s.Admitted+s.Rejected != 20 || s.Limit != 16 {
				t.Fatal(s)
			}
		}
		if immediate.Stats().Rejected != 4 || wait.Stats().Rejected != 0 || wait.Stats().AdmittedAfterWait != 4 {
			t.Fatal(immediate.Stats(), wait.Stats())
		}
	})
}

func TestAdaptiveWaitHeadCanceledDuringPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := jethttp.NewAdaptiveLimitWithWait(1, 2, time.Second, 2, time.Second)
		hold, crash := make(chan struct{}), make(chan struct{})
		in := jethttp.Input{}
		run := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-hold
			return jethttp.Reply{Status: 204}
		})
		go run(t.Context(), in)
		go func() {
			defer func() {
				if recover() != "panic" {
					t.Error("lost panic")
				}
			}()
			g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
				<-crash
				panic("panic")
			})(t.Context(), in)
		}()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		go run(ctx, in)
		synctest.Wait()
		go run(t.Context(), in)
		synctest.Wait()
		cancel()
		close(crash)
		synctest.Wait()
		s := g.Stats()
		close(hold)
		synctest.Wait()
		if s.Waiting != 0 || s.Active != 2 || s.AdmittedAfterWait != 1 || s.Rejected != 0 || g.Stats().Active != 0 {
			t.Fatal("second waiter missed vacancy", s)
		}
	})
}
