package tcp

import (
	"context"
	"sync"
	"time"
)

// A synchronous action that polls Err needs no timer or cancellation
// channel. Install the standard Go context on first observation of Done,
// a derived context, or other values. The deadline never moves. A scope
// can be retained by callers and is never reused by another request.
type pollingContext struct {
	parent   context.Context
	deadline time.Time
	id       string

	mu       sync.Mutex
	inner    context.Context
	cancel   context.CancelFunc
	finished bool
}

// WithPollingRequest derives a timed context. Always cancel it after dispatch.
func WithPollingRequest(parent context.Context, id string, timeout time.Duration) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(timeout)
	if d, ok := parent.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c := &pollingContext{parent: parent, deadline: deadline, id: id}
	return c, c.finish
}

func (c *pollingContext) Deadline() (time.Time, bool) { return c.deadline, true }

func (c *pollingContext) Value(key any) any {
	if _, ok := key.(idKey); ok {
		return &c.id
	}
	return c.observable().Value(key)
}

func (c *pollingContext) Done() <-chan struct{} { return c.observable().Done() }

func (c *pollingContext) observable() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.initLocked()
}

func (c *pollingContext) initLocked() context.Context {
	if c.inner == nil {
		if c.finished {
			// Late subscribers must see the original cancellation, even if
			// the parent has since failed or the deadline has passed.
			c.inner, c.cancel = context.WithCancel(context.WithoutCancel(c.parent))
			c.cancel()
		} else {
			c.inner, c.cancel = context.WithDeadline(c.parent, c.deadline)
		}
	}
	return c.inner
}

func (c *pollingContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return context.Canceled
	}
	if c.inner != nil {
		return c.inner.Err()
	}
	if c.parent.Err() != nil || time.Until(c.deadline) <= 0 {
		return c.initLocked().Err()
	}
	return nil
}

func (c *pollingContext) finish() {
	c.mu.Lock()
	if c.inner == nil && !c.finished {
		if c.parent.Err() != nil || time.Until(c.deadline) <= 0 {
			c.initLocked()
		} else {
			c.finished = true
		}
	}
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
