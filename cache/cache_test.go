package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func want(t *testing.T, c *Cache, key, val string) {
	t.Helper()
	got, ok, err := Get[string](t.Context(), c, key)
	if err != nil || ok != (val != "") || got != val {
		t.Fatalf("%s = %q, %t, %v, want %q", key, got, ok, err, val)
	}
}

func TestLRUAndTags(t *testing.T) {
	ctx := t.Context()
	c := NewMemory(2)
	put := func(key string, tags ...string) {
		if err := Set(ctx, c, key, key, time.Minute, tags...); err != nil {
			t.Fatal(err)
		}
	}
	tags := []string{"tea", "shop"}
	put("a", tags...)
	tags[0] = "edited"
	put("b", "shop")
	want(t, c, "a", "a")
	put("c", "coffee")
	want(t, c, "b", "")
	put("c", "new")
	if err := c.Invalidate(ctx, "coffee", "tea"); err != nil {
		t.Fatal(err)
	}
	want(t, c, "a", "")
	want(t, c, "c", "c")
	if err := c.Delete(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	want(t, c, "c", "")
}

func TestExpirationAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := NewMemory(10)
		for _, key := range []string{"a", "b", "c"} {
			if err := Set(ctx, c, key, key, time.Second); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Second)
		want(t, c, "a", "")
		if n, err := c.Prune(ctx); n != 2 || err != nil {
			t.Fatalf("pruned %d: %v", n, err)
		}
		if err := Set(ctx, c, "d", "d", time.Second); err != nil {
			t.Fatal(err)
		}
		go func() {
			if err := c.RunCleanup(ctx, time.Second); !errors.Is(err, context.Canceled) {
				t.Errorf("cleanup: %v", err)
			}
		}()
		synctest.Wait()
		want(t, c, "d", "d")
		time.Sleep(time.Second)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if n, err := c.Prune(t.Context()); n != 0 || err != nil {
			t.Fatalf("left %d: %v", n, err)
		}
	})
}

func TestRememberConcurrentCopies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewMemory(2)
		var calls atomic.Int32
		var group sync.WaitGroup
		for i := range 32 {
			group.Go(func() {
				got, err := Remember(t.Context(), c, "items", time.Minute, func(context.Context) ([]int, error) {
					calls.Add(1)
					time.Sleep(time.Second)
					return []int{42}, nil
				})
				if err != nil || len(got) != 1 || got[0] != 42 {
					t.Errorf("got %v: %v", got, err)
					return
				}
				got[0] = i
			})
		}
		group.Wait()
		got, ok, err := Get[[]int](t.Context(), c, "items")
		if err != nil || !ok || got[0] != 42 || calls.Load() != 1 {
			t.Fatalf("got %v, %v, calls %d", got, err, calls.Load())
		}
	})
}

func TestMutationDuringLoad(t *testing.T) {
	for _, op := range []string{"set", "delete", "invalidate"} {
		t.Run(op, func(t *testing.T) {
			c := NewMemory(3)
			ctx := t.Context()
			started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				_, err := Remember(ctx, c, "a", time.Minute, func(context.Context) (string, error) {
					close(started)
					<-finish
					return "stale", nil
				}, "shop")
				if err != nil {
					t.Error(err)
				}
			}()
			<-started
			var err error
			switch op {
			case "set":
				err = Set(ctx, c, "a", "new", time.Minute)
			case "delete":
				err = c.Delete(ctx, "a")
			case "invalidate":
				err = c.Invalidate(ctx, "shop")
			}
			if err != nil {
				t.Error(err)
			}
			v, err := Remember(ctx, c, "a", time.Minute, func(context.Context) (string, error) { return "new", nil }, "shop")
			close(finish)
			<-done
			if err != nil || v != "new" {
				t.Fatal(v, err)
			}
			want(t, c, "a", "new")
		})
	}
}

func TestFailedLoadsAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewMemory(2)
		ctx := t.Context()
		fail := errors.New("query failed")
		started, finish := make(chan struct{}), make(chan struct{})
		load := func(context.Context) (string, error) {
			close(started)
			<-finish
			return "", fail
		}
		go func() {
			if _, err := Remember(ctx, c, "a", time.Minute, load); !errors.Is(err, fail) {
				t.Error(err)
			}
		}()
		<-started
		waiter, cancel := context.WithCancel(ctx)
		go func() {
			if _, err := Remember(waiter, c, "a", time.Minute, load); !errors.Is(err, context.Canceled) {
				t.Errorf("waiter: %v", err)
			}
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(finish)
		synctest.Wait()
		want(t, c, "a", "")
		func() {
			defer func() {
				if recover() == nil {
					t.Error("missing panic")
				}
			}()
			Remember(ctx, c, "a", time.Minute, func(context.Context) (string, error) { panic("interrupted") })
		}()
		if _, err := Remember(ctx, c, "a", time.Minute, func(context.Context) (string, error) { return "ok", nil }); err != nil {
			t.Fatal(err)
		}
		want(t, c, "a", "ok")
	})
}

func TestRejectedValues(t *testing.T) {
	ctx := t.Context()
	c := NewMemory(1)
	for _, err := range []error{
		Set(ctx, c, "", 1, time.Second),
		Set(ctx, c, "a", 1, 0),
		Set(ctx, c, "a", 1, time.Minute, "bad\x00tag"),
		Set(ctx, c, "a", make(chan int), time.Minute),
		c.Invalidate(ctx), c.RunCleanup(ctx, 0),
	} {
		if err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if err := Set(ctx, c, "a", 123, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Get[string](ctx, c, "a"); ok || err == nil {
		t.Fatal("type mismatch accepted")
	}
}
