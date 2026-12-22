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

// Keep identity and cancellation in one single-use slot. Callers holding
// a context can retain only this bounded group, never connection buffers.
type monitoredScope struct {
	requestScope
	identity webpolicy.Identity
}

func (s *monitoredScope) Value(key any) any {
	if _, ok := key.(webpolicy.IdentityKey); ok && s.identity.ID != "" {
		return &s.identity
	}
	return s.requestScope.Value(key)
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
const initialMonitoredSlots = 4

// On 64-bit Go, 31 identities plus allocator metadata fit in a 1 KiB
// allocation. A 32nd pushes the whole batch into a larger size class.
const monitoredSlots = 31

type requestScopes struct {
	parent           *scopeState
	unused           []requestScope
	monitored        []monitoredScope
	eager            uint8
	monitoredStarted bool
	input            webpolicy.TransportRequest
}

func newRequestScopes(parent context.Context) requestScopes {
	return requestScopes{parent: &scopeState{ctx: parent}}
}

func (b *requestScopes) serve(h http.Handler, w http.ResponseWriter, r *http.Request) (unexposed bool) {
	// Never unwrap user middleware, even if it embeds a monitor.
	monitor, monitored := h.(webpolicy.Monitored)
	if native, ok := w.(*response); monitored && ok && native.status == 0 && len(native.header) == 0 {
		b.input.Headers = &native.policy
	}
	ctx, cancel := b.begin()
	defer b.end(ctx, cancel)
	if monitored {
		b.input.Context = ctx
		monitor(w, r, &b.input)
		unexposed = b.input.Reusable
		b.input = webpolicy.TransportRequest{Stream: b.input.Stream}
		return unexposed
	}
	// A bare ServeMux already picked the winner during the native probe.
	// A wrapper or a different mux must still see the original request.
	if match := b.input.Match; match.Route != nil {
		b.input = webpolicy.TransportRequest{}
		if mux, ok := h.(*http.ServeMux); ok && mux == match.Mux {
			match.Route.SendContext(w, r, ctx, match.Value)
			return true
		}
	}
	*r = *r.WithContext(ctx)
	h.ServeHTTP(w, r)
	return false
}

func (b *requestScopes) begin() (context.Context, context.CancelFunc) {
	// Sample one in eight handlers when cancellation is frequently observed.
	if b.eager > 0 {
		b.eager--
		return context.WithCancel(b.parent.ctx)
	}
	if b.input.Match.Route != nil && b.input.Headers != nil {
		if len(b.monitored) == 0 {
			n := monitoredSlots
			if !b.monitoredStarted {
				n = initialMonitoredSlots
				b.monitoredStarted = true
			}
			b.monitored = make([]monitoredScope, n)
		}
		s := &b.monitored[0]
		b.monitored = b.monitored[1:]
		// An empty suffix still roots its backing array and every ID in it
		// while the socket waits for more work. Escaped contexts own their
		// slots independently, so release the connection's reference only.
		if len(b.monitored) == 0 {
			b.monitored = nil
		}
		s.state.Store(b.parent)
		b.input.Identity = &s.identity
		return s, nil
	}
	if len(b.unused) == 0 {
		b.unused = make([]requestScope, scopeSlots)
	}
	s := &b.unused[0]
	b.unused = b.unused[1:]
	if len(b.unused) == 0 {
		b.unused = nil
	}
	s.state.Store(b.parent)
	return s, nil
}

func (b *requestScopes) end(ctx context.Context, cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	} else if ctx.(interface{ finish(*scopeState) bool }).finish(b.parent) {
		b.eager = scopeSampleInterval - 1
	}
}
