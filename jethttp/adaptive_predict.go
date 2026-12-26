package jethttp

import (
	"context"
	"time"
)

// NewPredictiveLimit enables an experimental, deadline-aware FIFO at the
// maximum limit. Like NewAdaptiveLimitWithWait it bounds both queue length
// and time. Only excess arrivals are forecast. Until eight successful
// samples are available it refuses excess work immediately.
func NewPredictiveLimit(minimum, maximum int, target time.Duration, slots int, wait time.Duration) (*AdaptiveLimit, error) {
	g, err := NewAdaptiveLimitWithWait(minimum, maximum, target, slots, wait)
	if err != nil {
		return nil, err
	}
	g.forecast = &admissionForecast{}
	return g, nil
}

// Protected by the limiter mutex. A single estimate is meaningful only for
// actions with similar service times sharing the same dependency.
type admissionForecast struct {
	service, deviation time.Duration
	fullSince          time.Time
	samples            int
}

func (f *admissionForecast) observe(elapsed time.Duration, failed bool) {
	if failed {
		*f = admissionForecast{}
		return
	}
	// Smooth successful action times without multiplying durations.
	elapsed = max(elapsed, time.Nanosecond)
	if f.samples == 0 {
		f.service = elapsed
	} else {
		delta := elapsed - f.service
		if delta < 0 {
			delta = -delta
		}
		f.deviation += (delta - f.deviation) / 8
		f.service += (elapsed - f.service) / 8
	}
	f.samples = min(8, f.samples+1)
}

// Allow for the action after waiting. Reserve time under both the request
// deadline and target, without assuming the queue is the only source of delay.
func (g *AdaptiveLimit) waitBudget(ctx context.Context, start, now time.Time) time.Duration {
	f := g.forecast
	if f.samples < 8 || now.Sub(g.lastSample) > max(time.Second, g.target) {
		return 0
	}
	budget := g.target - now.Sub(start)
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub(now))
	}
	// Reserve a smoothed absolute deviation for variable service times.
	if budget <= f.service || budget-f.service <= f.deviation {
		return 0
	}
	return budget - f.service - f.deviation
}

// Estimate one completion per service/limit interval. For a synchronized
// batch, all occupied slots have already run at least since fullSince.
// Division avoids overflowing durations for a large configured queue.
func (g *AdaptiveLimit) canQueue(budget time.Duration, now time.Time) bool {
	if budget <= 0 {
		return false
	}
	f := g.forecast
	ahead := g.stats.Waiting - (g.stats.Limit - g.stats.Active)
	if ahead < 0 {
		return true
	}
	if ahead < g.stats.Limit && !f.fullSince.IsZero() && now.Sub(f.fullSince) >= f.service-budget {
		return true
	}
	interval := 1 + (f.service-1)/time.Duration(g.stats.Limit)
	return time.Duration(ahead) < budget/interval
}
