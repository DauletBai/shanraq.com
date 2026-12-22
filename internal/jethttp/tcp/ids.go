package tcp

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"time"
)

const idLength = 26
const batchIDs = 16

// One cursor per connection goroutine. Start with a single ID, then
// eight for short connections. Only longer streams reserve sixteen.
// Each block uses a multiple of five random bytes so base32 uses every
// bit and has no padding. The parent, if set, is fixed for this cursor.
type requestIDs struct {
	parent        context.Context
	group         *requestGroup
	remaining     string
	first, warmed bool
}

func (ids *requestIDs) next() string {
	if !ids.first {
		ids.first = true
		return rand.Text()[:idLength]
	}
	if ids.remaining == "" {
		ids.refill()
	}
	id := ids.remaining[:idLength]
	ids.remaining = ids.remaining[idLength:]
	return id
}

func (ids *requestIDs) refill() {
	var text [batchIDs * idLength]byte
	var random [len(text) * 5 / 8]byte
	n := len(text)
	if !ids.warmed {
		n /= 2
		ids.warmed = true
	}
	rand.Read(random[:n*5/8])
	base32.StdEncoding.Encode(text[:n], random[:n*5/8])
	ids.remaining = string(text[:n])
	if ids.parent != nil && n == len(text) {
		ids.group = &requestGroup{parent: ids.parent, text: ids.remaining, base: time.Now()}
	}
}

// A retained context pins only the immutable block and its parent,
// never the cursor, sibling cancellation states or subsequent blocks.
type requestGroup struct {
	parent context.Context
	text   string
	base   time.Time
}

type groupedContext struct {
	pollingState
	group   *requestGroup
	offset  int
	expires time.Duration
}

func (ids *requestIDs) scope(timeout time.Duration) *groupedContext {
	// Share the clock origin, never the request budget. Use the monotonic
	// clock for elapsed time, including when a connection has been idle.
	g := ids.group
	elapsed := time.Since(g.base)
	expires := elapsed + timeout
	// Use an absolute deadline when the offset would overflow or the
	// parent has an earlier deadline (possibly without a monotonic clock).
	d, ok := g.parent.Deadline()
	if (timeout > 0 && expires < elapsed) || (ok && d.Before(g.base.Add(expires))) {
		g = &requestGroup{parent: g.parent, text: g.text, base: requestDeadline(g.parent, timeout)}
		expires = 0
	}
	return &groupedContext{
		group:   g,
		expires: expires,
		offset:  len(g.text) - len(ids.remaining) - idLength,
	}
}

func (c *groupedContext) Deadline() (time.Time, bool) { return c.group.base.Add(c.expires), true }
func (c *groupedContext) observer() *observation {
	return c.observe(c.group.parent, c.group.base.Add(c.expires))
}
func (c *groupedContext) id() string { return c.group.text[c.offset : c.offset+idLength] }
func (c *groupedContext) Value(key any) any {
	if _, ok := key.(idKey); ok {
		return c
	}
	return c.observer().ctx.Value(key)
}
func (c *groupedContext) Done() <-chan struct{} { return c.observer().ctx.Done() }
func (c *groupedContext) Err() error            { return c.err(c.group.parent, c.group.base, c.expires) }
func (c *groupedContext) finish()               { c.complete(c.group.parent, c.group.base, c.expires) }
