package jethttp_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/jethttp"
)

func TestPredictiveBudget(t *testing.T) {
	if _, err := jethttp.NewPredictiveLimit(1, 1, time.Millisecond, 1, time.Second); err == nil {
		t.Fatal("accepted excessive wait")
	}
	for _, maxActive := range []int{1, 2} {
		synctest.Test(t, func(t *testing.T) {
			const ms = time.Millisecond
			g, err := jethttp.NewPredictiveLimit(1, maxActive, 10*ms, 4, 3*ms)
			if err != nil {
				t.Fatal(err)
			}
			ctx, in := t.Context(), jethttp.Input{}
			work := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
				time.Sleep(6 * ms)
				return jethttp.Reply{Status: 200}
			})
			refuse := func(ctx context.Context) {
				t.Helper()
				start := time.Now()
				if r := work(ctx, in); r.RetryAfterSeconds != 1 || time.Since(start) != 0 {
					t.Fatal("expected immediate refusal", r, g.Stats())
				}
			}
			fill := func() {
				for range maxActive {
					go work(ctx, in)
				}
				synctest.Wait()
			}
			for range 7 {
				work(ctx, in)
			}
			fill()
			refuse(ctx) // seven samples
			time.Sleep(7 * ms)
			fill()
			time.Sleep(5 * ms)
			short, cancel := context.WithTimeout(ctx, 6*ms)
			defer cancel()
			refuse(short) // no deadline budget left for waiting
			enough, stop := context.WithTimeout(ctx, 7500*time.Microsecond)
			defer stop()
			start := time.Now()
			if r := work(enough, in); r.Status != 200 || time.Since(start) != 7*ms {
				t.Fatal("deadline budget counted twice", r, g.Stats())
			}
			if s := g.Stats(); s.AdmittedAfterWait != 1 || s.RejectedByPrediction != 2 || s.RejectedAtMax != 2 || s.Active != 0 || s.Waiting != 0 {
				t.Fatal(s)
			}
			time.Sleep(2 * time.Second)
			fill()
			time.Sleep(5 * ms)
			refuse(ctx) // stale estimate
			time.Sleep(2 * ms)
		})
	}
}

func TestPredictiveQueuePositionAndFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ms = time.Millisecond
		g, _ := jethttp.NewPredictiveLimit(2, 4, 10*ms, 4, 3*ms)
		ctx, in := t.Context(), jethttp.Input{}
		warm := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(8 * ms)
			return jethttp.Reply{Status: 200}
		})
		for range 8 {
			warm(ctx, in)
		}
		hold := make(chan struct{})
		fail := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			<-hold
			return jethttp.Reply{Status: 503}
		})
		for range 4 {
			go fail(ctx, in)
		}
		synctest.Wait()
		go warm(ctx, in)
		synctest.Wait()
		if s := g.Stats(); s.Waiting != 1 {
			t.Fatal(s)
		}
		// One completion every 2 ms. The second position exceeds the budget.
		start := time.Now()
		if r := warm(ctx, in); r.RetryAfterSeconds != 1 || time.Since(start) != 0 {
			t.Fatal(r)
		}
		hold <- struct{}{}
		synctest.Wait()
		s := g.Stats()
		close(hold)
		synctest.Wait()
		if s.Waiting != 0 || s.AdmittedAfterWait != 0 || s.RejectedByPrediction != 2 || s.Active != 3 {
			t.Fatal("did not recheck after downstream failure", s)
		}
	})
}

func TestPredictiveShortenedWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ms = time.Millisecond
		g, _ := jethttp.NewPredictiveLimit(1, 1, 10*ms, 1, 3*ms)
		ctx, in := t.Context(), jethttp.Input{}
		delay := 8 * ms
		h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(delay)
			return jethttp.Reply{Status: 204}
		})
		for range 8 {
			h(ctx, in)
		}
		delay = 15 * ms
		go h(ctx, in)
		time.Sleep(7 * ms)
		start := time.Now()
		r := h(ctx, in)
		if s := g.Stats(); time.Since(start) != 2*ms || r.Status != 503 || s.RejectedByPrediction != 1 || s.Waiting != 0 {
			t.Error("expected 2 ms budget", s)
		}
		time.Sleep(7 * ms)
	})
}

func TestPredictiveCanceledHead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ms = time.Millisecond
		g, _ := jethttp.NewPredictiveLimit(1, 1, 10*ms, 2, 3*ms)
		ctx, in := t.Context(), jethttp.Input{}
		h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply {
			time.Sleep(ms)
			return jethttp.Reply{Status: 204}
		})
		for range 8 {
			h(ctx, in)
		}
		go h(ctx, in)
		synctest.Wait()
		head, cancel := context.WithCancel(ctx)
		defer cancel()
		withdrawn, next := make(chan jethttp.Reply, 1), make(chan jethttp.Reply, 1)
		go func() { withdrawn <- h(head, in) }()
		synctest.Wait()
		go func() { next <- h(ctx, in) }()
		synctest.Wait()
		if s := g.Stats(); s.Waiting != 2 {
			t.Fatal(s)
		}
		cancel()
		if r := <-withdrawn; r.Status != 503 || r.RetryAfterSeconds != 0 {
			t.Fatal(r)
		}
		if r := <-next; r.Status != 204 {
			t.Fatal(r)
		}
		if s := g.Stats(); s.Waiting != 0 || s.Active != 0 || s.AdmittedAfterWait != 1 ||
			s.Rejected != 0 || s.RejectedByPrediction != 0 || s.Admitted != 10 {
			t.Fatal(s)
		}
	})
}

func TestPredictiveAllocationBudget(t *testing.T) {
	g, _ := jethttp.NewPredictiveLimit(1, 8, time.Second, 4, time.Millisecond)
	ctx := t.Context()
	h := g.Middleware(func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 204} })
	if n := testing.AllocsPerRun(1000, func() { h(ctx, jethttp.Input{}) }); n != 0 {
		t.Fatal(n)
	}
}
