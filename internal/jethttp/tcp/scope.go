package tcp

import (
	"context"
	"sync/atomic"
	"time"
)

// A synchronous action polling Err needs neither a timer nor a channel.
// The request owns its immutable metadata even after the action returns.
type pollingContext struct {
	pollingState
	deadline time.Time
	parent   context.Context
	id       string
}

type pollingState struct {
	state atomic.Pointer[observation]
}

// Publish the context and its cancel function together. The only transitions
// are nil -> observed, or nil -> finished -> already canceled observation.
type observation struct {
	ctx    context.Context
	cancel context.CancelFunc
}

var finishedScope = &observation{}

func newPollingContext(parent context.Context, id string, timeout time.Duration) *pollingContext {
	return &pollingContext{deadline: requestDeadline(parent, timeout), parent: parent, id: id}
}

func requestDeadline(parent context.Context, timeout time.Duration) time.Time {
	deadline := time.Now().Add(timeout)
	if d, ok := parent.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	return deadline
}

func (c *pollingContext) Deadline() (time.Time, bool) { return c.deadline, true }

func (c *pollingContext) Value(key any) any {
	if _, ok := key.(idKey); ok {
		return &c.id
	}
	return c.observe(c.parent, c.deadline).ctx.Value(key)
}

func (c *pollingContext) Done() <-chan struct{} { return c.observe(c.parent, c.deadline).ctx.Done() }

func (c *pollingContext) Err() error { return c.err(c.parent, c.deadline, 0) }
func (c *pollingContext) finish()    { c.complete(c.parent, c.deadline, 0) }

func (c *pollingState) observe(parent context.Context, deadline time.Time) *observation {
	for {
		s := c.state.Load()
		if s != nil && s != finishedScope {
			return s
		}
		next := new(observation)
		if s == finishedScope {
			// Preserve parent values, but never inherit a later failure.
			next.ctx, next.cancel = context.WithCancel(context.WithoutCancel(parent))
			next.cancel()
		} else {
			next.ctx, next.cancel = context.WithDeadline(parent, deadline)
		}
		if c.state.CompareAndSwap(s, next) {
			return next
		}
		// A competing observer or finish won. Release the unused timer.
		next.cancel()
	}
}

func (c *pollingState) err(parent context.Context, base time.Time, offset time.Duration) error {
	switch s := c.state.Load(); s {
	case nil:
		if parent.Err() == nil && time.Since(base) < offset {
			return nil
		}
		return c.observe(parent, base.Add(offset)).ctx.Err()
	case finishedScope:
		return context.Canceled
	default:
		return s.ctx.Err()
	}
}

func (c *pollingState) complete(parent context.Context, base time.Time, offset time.Duration) {
	s := c.state.Load()
	if s == nil {
		if parent.Err() == nil && time.Since(base) < offset && c.state.CompareAndSwap(nil, finishedScope) {
			return
		}
		s = c.observe(parent, base.Add(offset))
	}
	if s != finishedScope {
		s.cancel()
	}
}
