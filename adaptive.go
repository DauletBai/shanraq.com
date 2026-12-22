package shanraq

import (
	"container/list"
	"context"
	"net/http"
	"sync"
	"time"

	"shanraq.com/internal/respond"
)

// AdaptiveOptions bounds the work sharing one downstream service.
// Target covers handler execution only. Set Queue and MaxWait together
// to allow a bounded wait for admission. Both default to zero.
type AdaptiveOptions struct {
	Min, Max int
	Target   time.Duration
	Queue    int
	MaxWait  time.Duration
}

// AdaptiveLimit schedules short HTTP handlers in one process. Share an
// instance across routes using the same resource. Do not copy it.
type AdaptiveLimit struct {
	opts                     AdaptiveOptions
	mu                       sync.Mutex
	stats                    AdaptiveStats
	waiters                  list.List
	epoch                    uint64
	samples, slow, saturated int
}

// AdaptiveStats reports current occupancy and cumulative admission failures.
// Rejected counts full queues. Expired counts wait timeouts.
type AdaptiveStats struct {
	Limit, Active, Waiting int
	Rejected, Expired      uint64
}

// NewAdaptiveLimit starts at Min. Invalid bounds panic during setup.
func NewAdaptiveLimit(o AdaptiveOptions) *AdaptiveLimit {
	if o.Min < 1 || o.Max < o.Min || o.Target <= 0 || o.Queue < 0 || o.MaxWait < 0 || (o.Queue == 0) != (o.MaxWait == 0) {
		panic("shanraq: invalid adaptive concurrency settings")
	}
	return &AdaptiveLimit{opts: o, stats: AdaptiveStats{Limit: o.Min}}
}

// Stats returns a consistent snapshot without running the controller.
func (a *AdaptiveLimit) Stats() AdaptiveStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.stats
	s.Waiting = a.waiters.Len()
	return s
}

// HTTP runs the handler synchronously. Excess work gets HTTP 503.
// A canceled waiter leaves without invoking the handler.
func (a *AdaptiveLimit) HTTP(next http.Handler) http.Handler {
	if next == nil || a.opts.Min == 0 {
		panic("shanraq: invalid adaptive handler")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		slot, ok := a.admit(w, ctx)
		if !ok {
			return
		}
		defer slot.release(a, ctx)
		next.ServeHTTP(w, r)
		slot.completed = true
	})
}

// GetBoundedJSONWithLimit registers a [GetBoundedJSON] lookup with shared
// adaptive admission on both readhttp and net/http. The slot covers the
// callback and JSON encoding. Queue time and error rendering are excluded.
// Use the same limit for routes competing for the same downstream resource.
func GetBoundedJSONWithLimit[T any](m Registrar, path string, limit *AdaptiveLimit, fn func(context.Context, string) (T, error)) {
	if limit == nil || limit.opts.Min == 0 {
		panic("shanraq: invalid adaptive limit")
	}
	route := respond.NewLookup(path, fn, WriteError)
	route.Bounded = true
	// Retain the exact lookup type for route selection and handoff. Wrapping
	// the mux itself would move all its requests to the standard server.
	send := route.Send
	route.Send = func(w http.ResponseWriter, ctx context.Context, value string) error {
		slot, ok := limit.admit(w, ctx)
		if !ok {
			return nil
		}
		defer slot.release(limit, ctx)
		err := send(w, ctx, value)
		slot.completed = true
		return err
	}
	m.Handle(route.Pattern, route)
}

type admission struct {
	start     time.Time
	epoch     uint64
	completed bool
}

func (a *AdaptiveLimit) admit(w http.ResponseWriter, ctx context.Context) (admission, bool) {
	if ctx.Err() != nil {
		return admission{}, false
	}
	epoch, ok := a.acquire(ctx)
	if !ok {
		if ctx.Err() == nil {
			busyResponse(w)
		}
		return admission{}, false
	}
	slot := admission{start: time.Now(), epoch: epoch}
	if ctx.Err() != nil {
		slot.release(a, ctx)
		return admission{}, false
	}
	return slot, true
}

func (slot *admission) release(a *AdaptiveLimit, ctx context.Context) {
	elapsed := time.Since(slot.start)
	valid := slot.completed && ctx.Err() == nil
	a.mu.Lock()
	if valid && slot.epoch == a.epoch {
		a.observe(elapsed)
	}
	a.stats.Active--
	a.dispatch()
	a.mu.Unlock()
}

func (a *AdaptiveLimit) acquire(ctx context.Context) (uint64, bool) {
	a.mu.Lock()
	if a.stats.Active < a.stats.Limit {
		a.stats.Active++
		epoch := a.epoch
		a.mu.Unlock()
		return epoch, true
	}
	if a.waiters.Len() >= a.opts.Queue {
		a.stats.Rejected++
		a.mu.Unlock()
		return 0, false
	}

	until := time.Now().Add(a.opts.MaxWait)
	ready := make(chan struct{})
	entry := a.waiters.PushBack(ready)
	a.mu.Unlock()
	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()
	select {
	case <-ready:
	case <-timer.C:
	case <-ctx.Done():
	}

	canceled := ctx.Err() != nil
	a.mu.Lock()
	defer a.mu.Unlock()
	// A grant and cancellation can race. The dispatcher removes the
	// entry and reserves a slot before closing ready under this mutex.
	expired := !time.Now().Before(until)
	select {
	case <-ready:
		if !canceled && !expired {
			return a.epoch, true
		}
		a.stats.Active--
		a.dispatch()
	default:
		a.waiters.Remove(entry)
	}
	if !canceled {
		a.stats.Expired++
	}
	return 0, false
}

// Always reserve capacity for existing waiters before admitting newcomers.
func (a *AdaptiveLimit) dispatch() {
	for a.stats.Active < a.stats.Limit && a.waiters.Len() > 0 {
		a.stats.Active++
		close(a.waiters.Remove(a.waiters.Front()).(chan struct{}))
	}
}

// Use disjoint windows. A new limit needs fresh observations, so ignore
// completions from the previous epoch. Never interrupt work on a decrease.
func (a *AdaptiveLimit) observe(elapsed time.Duration) {
	const window = 32
	a.samples++
	if elapsed > a.opts.Target {
		a.slow++
	}
	if a.stats.Active >= a.stats.Limit {
		a.saturated++
	}
	if a.samples < window {
		return
	}

	old := a.stats.Limit
	switch {
	case a.slow >= window/4:
		a.stats.Limit = max(a.opts.Min, old-max(1, old/4))
	case a.slow <= window/16 && a.saturated >= window/2 && old < a.opts.Max:
		a.stats.Limit++
	}
	if old != a.stats.Limit {
		a.epoch++
	}
	a.samples, a.slow, a.saturated = 0, 0, 0
}
