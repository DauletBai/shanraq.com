package postgres

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	shnrq "shanraq.com"
)

// ErrBusy means the queue was full or its wait budget expired before work began.
var ErrBusy = errors.New("postgres: database capacity exhausted")

// Gate bounds concurrent units of work and their waiters in a single process.
// Share one gate across callers competing for the same connection budget.
type Gate struct {
	active, waiting chan struct{}
	maxWait         time.Duration
	rejected        atomic.Uint64
	expired         atomic.Uint64
}

// NewGate accepts a positive concurrency limit. Set both queue and maxWait to
// zero to reject excess work immediately. Otherwise both must be positive.
func NewGate(limit, queue int, maxWait time.Duration) (*Gate, error) {
	if limit < 1 || queue < 0 || maxWait < 0 || (queue == 0) != (maxWait == 0) {
		return nil, errors.New("postgres: invalid admission limits")
	}
	return &Gate{active: make(chan struct{}, limit), waiting: make(chan struct{}, queue), maxWait: maxWait}, nil
}

// GateStats samples current occupancy and cumulative refusals since construction.
// Caller cancellation does not count as a refusal.
type GateStats struct {
	Active, Waiting   int
	Rejected, Expired uint64
}

func (g *Gate) Stats() GateStats {
	return GateStats{len(g.active), len(g.waiting), g.rejected.Load(), g.expired.Load()}
}

func (g *Gate) wait(ctx context.Context) error {
	select {
	case g.waiting <- struct{}{}:
		defer func() { <-g.waiting }()
	default:
		g.rejected.Add(1)
		return ErrBusy
	}
	// The request may already have a shorter cancellation timer. Avoid
	// allocating a second timer on that path, only when Done is observable.
	done := ctx.Done()
	var timeout <-chan time.Time
	if deadline, ok := ctx.Deadline(); !ok || done == nil || time.Until(deadline) > g.maxWait {
		timer := time.NewTimer(g.maxWait)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case g.active <- struct{}{}:
		return nil
	case <-done:
		return ctx.Err()
	case <-timeout:
		if err := ctx.Err(); err != nil {
			return err
		}
		g.expired.Add(1)
		return ErrBusy
	}
}

// Do runs work synchronously under the original context. The wait budget
// applies only to admission. Acquire once around the entire transaction.
func (g *Gate) Do(ctx context.Context, work func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g.active <- struct{}{}:
	default:
		if err := g.wait(ctx); err != nil {
			return err
		}
	}
	defer func() { <-g.active }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return work()
}

// Middleware holds one database slot per action. Mount only on short database routes.
func (g *Gate) Middleware(next shnrq.Action) shnrq.Action {
	return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		var reply shnrq.Reply
		err := g.Do(ctx, func() error { reply = next(ctx, in); return nil })
		if err != nil {
			return shnrq.Reply{Status: 503, RetryAfterSeconds: 1, Body: []byte(`{"error":"unavailable"}`)}
		}
		return reply
	}
}
