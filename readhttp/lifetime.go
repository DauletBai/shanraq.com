package readhttp

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"shanraq.com/internal/webpolicy"
)

// Connection contexts carry no values or deadlines. An unobserved Done
// channel can share the standard canceled state after the handler returns.
var completed = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// One immutable state is shared by the connection until Done is observed.
// A scope moves exactly once, either to a private cancellable child or to
// nil (finished without observing Done). It never refers to a request.
type scopeState struct {
	ctx    context.Context
	cancel context.CancelFunc
}

type requestScope struct {
	state atomic.Pointer[scopeState]
}

func (s *requestScope) current() context.Context {
	if state := s.state.Load(); state != nil {
		return state.ctx
	}
	return completed
}

func (s *requestScope) Deadline() (time.Time, bool) { return s.current().Deadline() }
func (s *requestScope) Err() error                  { return s.current().Err() }
func (s *requestScope) Value(key any) any           { return s.current().Value(key) }

func (s *requestScope) Done() <-chan struct{} {
	state := s.state.Load()
	if state == nil {
		return completed.Done()
	}
	if state.cancel != nil {
		return state.ctx.Done()
	}
	ctx, cancel := context.WithCancel(state.ctx)
	if s.state.CompareAndSwap(state, &scopeState{ctx, cancel}) {
		return ctx.Done()
	}
	// Another observer or handler completion won the transition.
	cancel()
	return s.current().Done()
}

// Only the serving goroutine finishes the scope, exactly once.
func (s *requestScope) finish(parent *scopeState) bool {
	if s.state.CompareAndSwap(parent, nil) {
		return false
	}
	s.state.Load().cancel()
	return true
}

// Each connection issues small groups of single-use scopes. They never
// reference the request, its headers or the socket buffers. Never refill
// old groups: a handler may still hold any previous context.
const scopeSampleInterval = 8
const scopeSlots = 32

type requestScopes struct {
	parent *scopeState
	unused []requestScope
	eager  int
}

func newRequestScopes(parent context.Context) requestScopes {
	return requestScopes{parent: &scopeState{ctx: parent}}
}

func (b *requestScopes) serve(h http.Handler, w http.ResponseWriter, r *http.Request) {
	ctx, cancel := b.begin()
	defer b.end(ctx, cancel)
	// The transport never reads r again. Never unwrap user middleware.
	if monitor, ok := h.(webpolicy.Monitored); ok {
		monitor(w, r, ctx)
		return
	}
	*r = *r.WithContext(ctx)
	h.ServeHTTP(w, r)
}

func (b *requestScopes) begin() (context.Context, context.CancelFunc) {
	// Sample one in eight handlers when cancellation is frequently observed.
	if b.eager > 0 {
		b.eager--
		return context.WithCancel(b.parent.ctx)
	}
	if len(b.unused) == 0 {
		b.unused = make([]requestScope, scopeSlots)
	}
	s := &b.unused[0]
	b.unused = b.unused[1:]
	s.state.Store(b.parent)
	return s, nil
}

func (b *requestScopes) end(ctx context.Context, cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	} else if ctx.(*requestScope).finish(b.parent) {
		b.eager = scopeSampleInterval - 1
	}
}
