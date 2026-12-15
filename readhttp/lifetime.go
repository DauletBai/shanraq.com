package readhttp

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// Connection contexts carry no values or deadlines. An unobserved Done
// channel can share the standard canceled state after the handler returns.
var completed = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// A scope initially delegates to the connection. Only a call to Done
// needs a private cancellation channel, including when deriving a child.
// Once observed, the channel must remain identical after handler return.
type requestScope struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *requestScope) current() context.Context {
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	return ctx
}

func (s *requestScope) Deadline() (time.Time, bool) { return s.current().Deadline() }
func (s *requestScope) Err() error                  { return s.current().Err() }
func (s *requestScope) Value(key any) any           { return s.current().Value(key) }

func (s *requestScope) Done() <-chan struct{} {
	s.mu.Lock()
	if s.cancel == nil && s.ctx != completed {
		s.ctx, s.cancel = context.WithCancel(s.ctx)
	}
	ctx := s.ctx
	s.mu.Unlock()
	return ctx.Done()
}

func (s *requestScope) finish() bool {
	s.mu.Lock()
	cancel := s.cancel
	if cancel == nil {
		s.ctx = completed
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// Each connection issues small groups of single-use scopes. They never
// reference the request, its headers or the socket buffers. Never refill
// old groups: a handler may still hold any previous context.
const scopeBatch = 8

type requestScopes struct {
	unused []requestScope
	eager  int
}

func (b *requestScopes) serve(parent context.Context, h http.Handler, w http.ResponseWriter, r *http.Request) {
	// Handlers awaiting cancellation already need a full child context.
	// Use it directly for the next seven requests, then sample again.
	if b.eager > 0 {
		b.eager--
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		*r = *r.WithContext(ctx)
	} else {
		if len(b.unused) == 0 {
			b.unused = make([]requestScope, scopeBatch)
		}
		s := &b.unused[0]
		b.unused = b.unused[1:]
		s.ctx = parent
		defer func() {
			if s.finish() {
				b.eager = scopeBatch - 1
			}
		}()
		*r = *r.WithContext(s)
	}
	h.ServeHTTP(w, r)
}
