package tcp

import (
	"context"
	"time"
)

// WithPollingRequest derives a timed context. Always cancel it after dispatch.
func WithPollingRequest(parent context.Context, id string, timeout time.Duration) (context.Context, context.CancelFunc) {
	c := newPollingContext(parent, id, timeout)
	return c, c.finish
}
