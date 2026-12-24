package jethttp

import (
	"context"
	"errors"
	"sync"
	"time"
)

// AdaptiveLimit bounds concurrent actions sharing one dependency and latency
// budget. Share one pointer across routes that use the same budget.
// It never starts a goroutine or interrupts an admitted action.
type AdaptiveLimit struct {
	// Keep the lock and frequently updated sample state together.
	mu                    sync.Mutex
	stats                 AdaptiveStats
	lastSample            time.Time
	samples, slow, severe int
	saturated, probing    bool

	minimum, maximum int
	target           time.Duration
	queue            *admissionQueue
	forecast         *admissionForecast

	windowStart    time.Time
	firstSevere    time.Time
	firstSlow      time.Time
	confirmed      bool
	generation     uint64
	windowRejected uint64
}

// AdaptiveStats is a consistent snapshot. Active can briefly exceed Limit
// while work admitted before a decrease finishes. Counters are cumulative.
type AdaptiveStats struct {
	Limit, Active        int
	Admitted, Rejected   uint64
	Increases, Decreases uint64
	// RejectedAtMax is the subset of Rejected at the configured ceiling.
	RejectedAtMax uint64
	// Waiting is current queue occupancy. AdmittedAfterWait is a subset of Admitted.
	Waiting           int
	AdmittedAfterWait uint64
	// RejectedByPrediction counts local refusals based on insufficient
	// history or predicted time. It is a subset of RejectedAtMax.
	RejectedByPrediction uint64
}

// NewAdaptiveLimit starts at maximum and rejects excess work immediately. Set maximum to a safe concurrency
// budget and target to the acceptable duration of the wrapped action,
// including downstream waits but excluding response delivery.
func NewAdaptiveLimit(minimum, maximum int, target time.Duration) (*AdaptiveLimit, error) {
	if minimum < 1 || maximum < minimum || target <= 0 {
		return nil, errors.New("jethttp: invalid adaptive limit or target")
	}
	return &AdaptiveLimit{
		minimum: minimum, maximum: maximum, target: target,
		stats: AdaptiveStats{Limit: maximum},
	}, nil
}

// Stats returns current occupancy, admission counts and limit adjustments.
func (g *AdaptiveLimit) Stats() AdaptiveStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Middleware rejects excess requests with 503 and Retry-After. Place it
// after authorization and before acquiring a connection or starting work.
func (g *AdaptiveLimit) Middleware(next Action) Action {
	if next == nil {
		return nil
	}
	return func(ctx context.Context, in Input) (reply Reply) {
		if ctx.Err() != nil {
			return Reply{Status: 503, Body: []byte(`{"error":"unavailable"}`)}
		}
		g.mu.Lock()
		ok, predicted := true, false
		if g.stats.Active >= g.stats.Limit || g.stats.Waiting != 0 {
			ok, predicted = g.waitLocked(ctx)
		}
		if !ok {
			if ctx.Err() != nil {
				g.mu.Unlock()
				return Reply{Status: 503, Body: []byte(`{"error":"unavailable"}`)}
			}
			g.stats.Rejected++
			if g.stats.Limit == g.maximum {
				g.stats.RejectedAtMax++
				if predicted {
					g.stats.RejectedByPrediction++
				}
			}
			g.mu.Unlock()
			return Reply{Status: 503, RetryAfterSeconds: 1, Body: []byte(`{"error":"busy"}`)}
		}
		g.stats.Active++
		g.stats.Admitted++
		if g.forecast != nil && g.stats.Active == g.maximum {
			g.forecast.fullSince = time.Now()
		}
		if g.stats.Waiting != 0 {
			g.wakeLocked()
		}
		generation := g.generation
		g.mu.Unlock()
		if g.minimum == g.maximum && g.forecast == nil {
			defer g.releaseFixed()
			return next(ctx, in)
		}
		start := time.Now()
		defer func() {
			g.finish(generation, start, reply.Status, ctx.Err())
		}()
		return next(ctx, in)
	}
}

// A fixed budget still accounts for occupancy on panic and cancellation.
func (g *AdaptiveLimit) releaseFixed() {
	g.mu.Lock()
	g.stats.Active--
	g.wakeLocked()
	g.mu.Unlock()
}

func (g *AdaptiveLimit) finish(generation uint64, start time.Time, status int, err error) {
	now := time.Now()
	elapsed := now.Sub(start)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stats.Waiting != 0 {
		defer g.wakeLocked()
	}
	full := g.stats.Active >= g.stats.Limit
	g.stats.Active--
	if g.forecast != nil {
		g.forecast.fullSince = time.Time{}
	}
	// Never let a previous limit's outstanding requests cause a second
	// decrease. Ignore cancellations, panics and unrelated error responses.
	timeout := err == context.DeadlineExceeded
	success := status >= 200 && status < 300
	if generation != g.generation || (!timeout && (err != nil || (!success && status != 503))) {
		return
	}
	// Completion timestamps are captured before locking to exclude lock
	// contention from action latency. Keep the window clock monotonic.
	if now.Before(g.lastSample) {
		now = g.lastSample
	}
	if now.Sub(g.lastSample) > max(time.Second, g.target) {
		g.probing = false
		g.samples = 0
		if g.forecast != nil {
			*g.forecast = admissionForecast{}
		}
	}
	failed := timeout || status == 503
	if g.forecast != nil {
		g.forecast.observe(elapsed, failed)
		if g.minimum == g.maximum {
			g.lastSample = now
			return
		}
	}
	if g.samples == 0 {
		g.windowStart = now
		g.windowRejected = g.stats.Rejected
		g.confirmed = false
		g.samples, g.slow, g.severe, g.saturated = 0, 0, 0, false
	}
	g.lastSample = now
	g.saturated = g.saturated || full
	g.samples++
	if failed || elapsed > g.target {
		// A whole batch can wake up late together. Require another slow
		// action started after that signal, unless the dependency failed.
		if g.slow == 0 {
			g.firstSlow = now
		}
		g.confirmed = g.confirmed || failed || start.After(g.firstSlow)
		g.slow++
	}
	if failed || elapsed/2 >= g.target {
		if g.severe == 0 {
			g.firstSevere = now
		}
		g.severe++
	} else {
		g.severe = 0
	}
	// A single scheduler pause can delay an entire batch. For latency
	// alone, confirm pressure with work started after the first signal.
	urgent := g.saturated && g.severe >= 8 && (failed || start.After(g.firstSevere))
	healthy := !urgent && g.saturated && g.slow*20 < g.samples
	window := 100 * time.Millisecond
	if healthy {
		window /= 2
		// First wait a normal window after a cut. Only accelerate a
		// successful probe when this window turned away work and all
		// sampled actions met the target. Observe at least two batches
		// before adding a single slot. A slow probe restores the usual pace.
		if g.probing && g.slow == 0 && g.stats.Rejected != g.windowRejected && g.samples/2 >= g.stats.Limit {
			window = min(window, max(10*time.Millisecond, g.target))
		}
	}
	if !urgent && (g.samples < 8 || now.Sub(g.windowStart) < window) {
		return
	}

	g.probing = false
	// Leave a neutral band between cutting capacity and probing for more.
	switch {
	case (urgent || (g.confirmed && g.slow*5 >= g.samples)) && g.stats.Limit > g.minimum:
		// A small pool should undo one unsuccessful probe at a time.
		current := g.stats.Limit
		next := current - max(1, current/4)
		if urgent {
			next = current / 2
		}
		g.stats.Limit = max(g.minimum, next)
		g.stats.Decreases++
		if g.forecast != nil {
			*g.forecast = admissionForecast{}
		}
		g.generation++
	case healthy && g.stats.Limit < g.maximum:
		g.stats.Limit++
		g.probing = true
		g.stats.Increases++
		g.generation++
	}
	g.samples = 0
}
