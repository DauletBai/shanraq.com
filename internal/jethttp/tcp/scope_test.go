package tcp

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLateScopeObservation(t *testing.T) {
	type tag struct{}
	parent, stop := context.WithCancelCause(context.WithValue(context.Background(), tag{}, "parent"))
	defer stop(nil)
	ctx, finish := WithPollingRequest(parent, "id", time.Minute)
	if ctx.Err() != nil || RequestID(ctx) != "id" {
		t.Fatal("invalid identity or cancellation")
	}
	finish()
	stop(errors.New("later shutdown"))
	if ctx.Err() != context.Canceled || context.Cause(ctx) != context.Canceled || ctx.Value(tag{}) != "parent" {
		t.Fatal("lost first cancellation or parent value")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("late observer blocked")
	}
	if ctx.Done() != ctx.Done() {
		t.Fatal("different channels")
	}
}

func TestScopeDeadline(t *testing.T) {
	for _, observe := range []bool{false, true} {
		ctx, finish := WithPollingRequest(context.Background(), "id", time.Millisecond)
		if observe {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("no deadline")
			}
		} else {
			d, _ := ctx.Deadline()
			time.Sleep(time.Until(d))
		}
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatal("timeout lost", observe)
		}
		finish()
		if context.Cause(ctx) != context.DeadlineExceeded {
			t.Fatal("cause changed")
		}
	}
	cause := errors.New("parent deadline")
	p, stop := context.WithDeadlineCause(context.Background(), time.Now().Add(-time.Second), cause)
	defer stop()
	ctx, finish := WithPollingRequest(p, "id", time.Minute)
	defer finish()
	d, _ := p.Deadline()
	if deadline, ok := ctx.Deadline(); !ok || deadline != d || ctx.Err() != context.DeadlineExceeded || context.Cause(ctx) != cause {
		t.Fatal("parent deadline")
	}
}

func TestPollThenCancel(t *testing.T) {
	for _, subscribe := range []bool{false, true} {
		parent, stop := context.WithCancelCause(context.Background())
		c := newPollingContext(parent, "request", time.Minute)
		if c.Err() != nil || c.state.Load() != nil {
			t.Fatal("ordinary poll materialized context")
		}
		if subscribe {
			_ = c.Done()
		}
		cause := errors.New("disconnected")
		stop(cause)
		if c.Err() != context.Canceled || context.Cause(c) != cause {
			t.Fatal("poll lost parent cancellation")
		}
		c.finish()
		if c.Err() != context.Canceled || context.Cause(c) != cause {
			t.Fatal("finish replaced cancellation")
		}
	}
}

func TestConcurrentScope(t *testing.T) {
	for range 100 {
		parent, stop := context.WithCancelCause(context.Background())
		ctx, finish := WithPollingRequest(parent, "correlation", time.Minute)
		start := make(chan struct{})
		var wg sync.WaitGroup
		cause := errors.New("shutdown")
		for _, f := range []func(){finish, finish, func() { stop(cause) }, func() {
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			select {
			case <-child.Done():
			case <-time.After(time.Second):
				t.Error("child blocked")
			}
			if child.Err() != context.Canceled || context.Cause(child) != context.Cause(ctx) {
				t.Error("child cause")
			}
		}, func() {
			done := ctx.Done()
			if ctx.Err() != nil {
				select {
				case <-done:
				default:
					t.Error("Err before Done")
				}
			}
			if RequestID(ctx) != "correlation" || ctx.Done() != done {
				t.Error("unstable metadata")
			}
		}} {
			wg.Go(func() { <-start; f() })
		}
		close(start)
		wg.Wait()
		if ctx.Err() != context.Canceled || (context.Cause(ctx) != cause && context.Cause(ctx) != context.Canceled) {
			t.Fatal("lost cancellation")
		}
	}
}

// Distinguish synchronous work from handlers which actually subscribe.
func BenchmarkRequestScope(b *testing.B) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	for _, mode := range []struct {
		name    string
		request requestFactory
	}{{"Eager", WithRequest}, {"Deferred", WithPollingRequest}} {
		for _, observe := range []bool{false, true} {
			name := "Poll"
			if observe {
				name = "Done"
			}
			b.Run(mode.name+"/"+name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					ctx, finish := mode.request(parent, "id", time.Second)
					if observe {
						_ = ctx.Done()
					}
					if ctx.Err() != nil || RequestID(ctx) != "id" {
						b.Fatal("invalid scope")
					}
					finish()
				}
			})
		}
	}
}

func TestConcurrentObservation(t *testing.T) {
	for _, late := range []bool{false, true} {
		parent, stop := context.WithCancelCause(context.Background())
		c := newPollingContext(parent, "req", time.Minute)
		if late {
			c.finish()
			if c.state.Load() != finishedScope {
				t.Fatal("finishing a polling request created an observer")
			}
		}
		const subscribers = 32
		channels := make([]<-chan struct{}, subscribers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range channels {
			wg.Go(func() {
				<-start
				channels[i] = c.Done()
			})
		}
		close(start)
		wg.Wait()
		cause := errors.New("parent stopped")
		stop(cause)
		c.finish()
		if late {
			cause = context.Canceled
		}
		for _, ch := range channels {
			if ch != c.Done() || context.Cause(c) != cause {
				t.Fatal("unstable channel or cancellation cause")
			}
			select {
			case <-ch:
			default:
				t.Fatal("subscriber left waiting")
			}
		}
	}
}

func TestFinishAfterDeadlineWithoutObserver(t *testing.T) {
	c := newPollingContext(context.Background(), "expired", -time.Second)
	c.finish()
	c.finish()
	if c.Err() != context.DeadlineExceeded || context.Cause(c) != context.DeadlineExceeded {
		t.Fatal("finish hid deadline")
	}
}

func TestPollingAllocationBudget(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	allocs := testing.AllocsPerRun(1000, func() {
		ctx := newPollingContext(parent, "req", time.Minute)
		defer ctx.finish()
		if RequestID(ctx) != "req" || ctx.Err() != nil || ctx.state.Load() != nil {
			t.Fatal("expected live polling request")
		}
	})
	if allocs > 1 {
		t.Fatalf("synchronous request scope used %.2f allocations, want at most one", allocs)
	}
}
