package jethttp

import (
	"container/list"
	"context"
	"errors"
	"time"
)

// NewAdaptiveLimitWithWait allows a short FIFO wait only at the configured
// maximum. A reduction invalidates pending admissions. The wait budget must
// be positive and no longer than target. Waiting uses the request goroutine
// and counts against its deadline, outside the measured action duration.
func NewAdaptiveLimitWithWait(minimum, maximum int, target time.Duration, slots int, wait time.Duration) (*AdaptiveLimit, error) {
	g, err := NewAdaptiveLimit(minimum, maximum, target)
	if err != nil {
		return nil, err
	}
	if slots < 1 || wait <= 0 || wait > target {
		return nil, errors.New("jethttp: invalid admission wait budget")
	}
	g.queue = &admissionQueue{slots: slots, wait: wait}
	return g, nil
}

type admissionQueue struct {
	slots   int
	wait    time.Duration
	pending list.List
}

// waitLocked enters and returns with g.mu held. The head owns the next
// vacancy until it claims it, expires or cancels. Never retry an action.
func (g *AdaptiveLimit) waitLocked(ctx context.Context) (admit, predicted bool) {
	q := g.queue
	if q == nil || g.stats.Limit != g.maximum || g.stats.Waiting >= q.slots {
		return false, false
	}
	start := time.Now()
	wait := q.wait
	if g.forecast != nil {
		wait = min(wait, g.waitBudget(ctx, start, start))
		if !g.canQueue(wait, start) {
			return false, true
		}
	}
	generation := g.generation
	wake := make(chan struct{}, 1)
	entry := q.pending.PushBack(wake)
	g.stats.Waiting++
	deadline := start.Add(wait)
	g.mu.Unlock()
	timer := time.NewTimer(time.Until(deadline))
	select {
	case <-wake:
	case <-ctx.Done():
	case <-timer.C:
	}
	timer.Stop()
	g.mu.Lock()
	head := entry == q.pending.Front()
	q.pending.Remove(entry)
	g.stats.Waiting--
	now := time.Now()
	ok := head && g.generation == generation && g.stats.Active < g.stats.Limit && ctx.Err() == nil && now.Before(deadline)
	if g.forecast != nil && g.generation == generation {
		predicted = (!now.Before(deadline) && wait < q.wait) || (ok && g.waitBudget(ctx, start, now) <= 0)
		ok = ok && !predicted
	}
	if ok {
		g.stats.AdmittedAfterWait++
	} else if head {
		g.wakeLocked()
	}
	return ok, predicted
}

// Only signal the head. Its admission or withdrawal passes on the signal
// when more capacity is available. Buffered signals never block a finisher.
func (g *AdaptiveLimit) wakeLocked() {
	if g.stats.Waiting > 0 && (g.stats.Limit < g.maximum || g.stats.Active < g.stats.Limit) {
		select {
		case g.queue.pending.Front().Value.(chan struct{}) <- struct{}{}:
		default:
		}
	}
}
