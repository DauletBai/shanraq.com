package observe

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Health is a liveness probe. It deliberately avoids external dependencies.
func Health(w http.ResponseWriter, _ *http.Request) { probe(w, true) }

func probe(w http.ResponseWriter, ok bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

type attempt struct {
	done chan struct{}
	ctx  context.Context
	ok   bool
}

// Ready checks dependencies sequentially within a shared deadline. Concurrent
// probes share one attempt. Checks must honor cancellation. A stuck check
// keeps readiness false without spawning additional workers.
func Ready(timeout time.Duration, checks ...func(context.Context) error) http.HandlerFunc {
	return ReadyUntil(context.Background(), timeout, checks...)
}

// ReadyUntil returns unavailable as soon as the application lifetime ends.
// In-flight probes stop waiting even if a dependency has not returned.
func ReadyUntil(lifetime context.Context, timeout time.Duration, checks ...func(context.Context) error) http.HandlerFunc {
	if timeout <= 0 {
		panic("observe: positive readiness timeout required")
	}
	if len(checks) == 0 {
		return func(w http.ResponseWriter, _ *http.Request) {
			probe(w, lifetime.Err() == nil)
		}
	}
	checks = slices.Clone(checks)
	var mu sync.Mutex
	var current *attempt
	start := func() *attempt {
		mu.Lock()
		defer mu.Unlock()
		if current != nil {
			return current
		}
		ctx, cancel := context.WithTimeout(lifetime, timeout)
		a := &attempt{done: make(chan struct{}), ctx: ctx}
		current = a
		go func() {
			defer func() {
				if recover() != nil || ctx.Err() != nil {
					a.ok = false
				}
				mu.Lock()
				current = nil
				close(a.done)
				mu.Unlock()
				cancel()
			}()
			for _, check := range checks {
				if ctx.Err() != nil || check(ctx) != nil {
					return
				}
			}
			a.ok = true
		}()
		return a
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if lifetime.Err() != nil {
			probe(w, false)
			return
		}
		a := start()
		select {
		case <-r.Context().Done():
			return
		case <-a.done:
			probe(w, a.ok && lifetime.Err() == nil)
		case <-a.ctx.Done():
			select {
			case <-a.done:
				probe(w, a.ok && lifetime.Err() == nil)
			default:
				probe(w, false)
			}
		}
	}
}
