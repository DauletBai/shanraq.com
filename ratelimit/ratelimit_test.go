package ratelimit

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewMemory(5)
		p := Policy{"reports", 2 * time.Second, 3}
		check := func(delay time.Duration, want Decision) {
			t.Helper()
			time.Sleep(delay)
			got, err := l.Allow(t.Context(), p, "one")
			if err != nil || got != want {
				t.Fatalf("got %+v, %v, want %+v", got, err, want)
			}
		}
		check(0, Decision{Allowed: true, Remaining: 2})
		check(0, Decision{Allowed: true, Remaining: 1})
		check(0, Decision{Allowed: true})
		check(0, Decision{RetryAfter: 2 * time.Second})
		check(1500*time.Millisecond, Decision{RetryAfter: 500 * time.Millisecond})
		check(500*time.Millisecond, Decision{Allowed: true})
		check(time.Second, Decision{RetryAfter: time.Second})
		check(8*time.Second, Decision{Allowed: true, Remaining: 2})
	})
}

func TestConcurrentBurst(t *testing.T) {
	l := NewMemory(8)
	p := Policy{"files", time.Hour, 7}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 128 {
		wg.Go(func() {
			<-start
			d, err := l.Allow(t.Context(), p, "same")
			if err != nil {
				t.Error(err)
			}
			if d.Allowed {
				accepted.Add(1)
			} else if d.RetryAfter <= 0 {
				t.Error("missing retry delay")
			}
		})
	}
	close(start)
	wg.Wait()
	if accepted.Load() != 7 {
		t.Fatal(accepted.Load())
	}
}

func TestCapacityAndPrune(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		l := NewMemory(2)
		p := Policy{"read", time.Second, 2}
		allow := func(key string) {
			t.Helper()
			d, err := l.Allow(ctx, p, key)
			if err != nil || !d.Allowed {
				t.Fatal(key, d, err)
			}
		}
		allow("one")
		allow("two")
		allow("one")
		if _, err := l.Allow(ctx, p, "three"); !errors.Is(err, ErrCapacity) {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		allow("three")
		if d, err := l.Allow(ctx, p, "one"); err != nil || !d.Allowed || d.Remaining != 0 {
			t.Fatal("active key lost", d, err)
		}
		time.Sleep(time.Second)
		if n, err := l.Prune(ctx); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		time.Sleep(time.Second)
		if n, err := l.Prune(ctx); n != 1 || err != nil {
			t.Fatal(n, err)
		}
	})
}

func TestPolicyIsolationAndValidation(t *testing.T) {
	l := NewMemory(8)
	p := Policy{"a", time.Minute, 1}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := l.Allow(ctx, p, "bc"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := l.Prune(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, invalid := range []Policy{{" ", time.Second, 1}, {"a", 0, 1}, {"a", time.Nanosecond, 1}, {"a", time.Second, 0}, {"a", time.Duration(math.MaxInt64 / 1000 * 1000), 2}} {
		if _, err := l.Allow(t.Context(), invalid, "bc"); err == nil {
			t.Fatal(invalid)
		}
	}
	if _, err := l.Allow(t.Context(), p, ""); err == nil {
		t.Fatal("empty key")
	}
	for _, tc := range []struct {
		p   Policy
		key string
	}{
		{p, "bc"}, {Policy{"ab", time.Minute, 1}, "c"}, {Policy{"a", time.Second, 1}, "bc"}, {Policy{"a", time.Minute, 2}, "bc"},
	} {
		if d, err := l.Allow(t.Context(), tc.p, tc.key); err != nil || !d.Allowed {
			t.Fatal(d, err)
		}
	}
}
