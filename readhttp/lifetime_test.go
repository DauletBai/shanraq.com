package readhttp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
	"shanraq.com/observe"
	"shanraq.com/security"
)

func TestRetainedScopesAcrossBatches(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	batch := newRequestScopes(parent)
	var kept []context.Context
	for i := range scopeSlots * 2 {
		r := new(http.Request)
		batch.serve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if ctx.Err() != nil {
				t.Fatal("new request canceled")
			}
			for _, prev := range kept {
				if prev == ctx || prev.Err() != context.Canceled || context.Cause(prev) != context.Canceled {
					t.Fatal("previous scope changed")
				}
			}
			kept = append(kept, ctx)
			if i == scopeSampleInterval+1 {
				_ = ctx.Done()
			}
		}), nil, r)
	}
	for _, ctx := range kept {
		select {
		case <-ctx.Done():
		default:
			t.Fatal("retained context is still active")
		}
	}
	if parent.Err() != nil {
		t.Fatal("canceled connection")
	}
}

func TestNativeScopeGrowth(t *testing.T) {
	var kept []context.Context
	var ids []string
	type item struct {
		ID string `json:"id"`
	}
	route := respond.NewLookup("/items/{id}", func(ctx context.Context, id string) (item, error) {
		kept = append(kept, ctx)
		ids = append(ids, observe.RequestID(ctx))
		return item{id}, nil
	}, nil)
	h, mux := monitorRoute(route)
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close()
	const count = 2*scopeSlots + 1
	replayServer(t, s, count)
	if len(kept) != count {
		t.Fatal("missing callbacks")
	}
	for i, ctx := range kept {
		if ctx.Err() != context.Canceled || ids[i] == "" || observe.RequestID(ctx) != ids[i] {
			t.Fatalf("retained context %d changed", i)
		}
	}
}

func TestRetainedRequestsAcrossBatches(t *testing.T) {
	const count = 2 * scopeSlots
	var kept []*http.Request
	h := replayHandler(nil)
	replay(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "test" || r.Context().Err() != nil {
			t.Fatal("new request inherited state")
		}
		h.ServeHTTP(w, r)
		r.Header["User-Agent"][0] = strconv.Itoa(len(kept))
		kept = append(kept, r)
	}), count)
	for i, r := range kept {
		id := "73"
		if i%2 != 0 {
			id = "42"
		}
		if r.RequestURI != "/items/"+id || r.URL.Path != r.RequestURI || r.PathValue("id") != id ||
			r.UserAgent() != strconv.Itoa(i) || r.Context().Err() != context.Canceled {
			t.Fatalf("retained request %d changed", i)
		}
	}
}

func TestScopeCancellationTree(t *testing.T) {
	for _, force := range []bool{false, true} {
		parent, stop := context.WithCancel(context.Background())
		batch := newRequestScopes(parent)
		var child, request context.Context
		var done <-chan struct{}
		var release context.CancelFunc
		after := make(chan struct{})
		batch.serve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			request = r.Context()
			if _, has := request.Deadline(); has {
				t.Fatal("unexpected deadline")
			}
			child, release = context.WithTimeout(request, time.Minute)
			done = request.Done()
			context.AfterFunc(child, func() { close(after) })
			if force {
				stop()
			}
		}), nil, new(http.Request))
		if request.Done() != done || request.Err() != context.Canceled || context.Cause(child) != context.Canceled {
			t.Fatal("cancellation did not propagate")
		}
		release()
		stop()
		select {
		case <-after:
		case <-time.After(time.Second):
			t.Fatal("child callback did not fire")
		}
	}
}

func TestScopeFirstObservationRace(t *testing.T) {
	for round := range 100 {
		parent, cancel := context.WithCancel(context.Background())
		state := &scopeState{ctx: parent}
		s := new(requestScope)
		s.state.Store(state)
		start := make(chan struct{})
		observed := make(chan struct{}, 4)
		var wg sync.WaitGroup
		var channels [4]<-chan struct{}
		for i := range channels {
			wg.Go(func() {
				<-start
				done := s.Done()
				channels[i] = done
				observed <- struct{}{}
				_ = s.Err()
				_ = s.Value(struct{}{})
				_, _ = s.Deadline()
				if done != s.Done() {
					t.Error("Done channel changed")
				}
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Error("missing cancellation")
				}
			})
		}
		close(start)
		// Exercise both competing first observers and immediate completion.
		if round%2 == 0 {
			<-observed
		}
		s.finish(state)
		wg.Wait()
		for _, ch := range channels {
			if ch != s.Done() || s.Err() != context.Canceled || context.Cause(s) != context.Canceled {
				t.Fatal("observers disagree about request cancellation")
			}
		}
		cancel()
	}
}

func TestScopePanic(t *testing.T) {
	batch := newRequestScopes(context.Background())
	for range 2 {
		var ctx context.Context
		func() {
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Error("lost panic")
				}
			}()
			batch.serve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ctx = r.Context()
				_ = ctx.Done()
				panic(http.ErrAbortHandler)
			}), nil, new(http.Request))
		}()
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("panic left request active")
		}
	}
}

func TestIdleConnectionReleasesHeaders(t *testing.T) {
	var headers http.Header
	h := replayHandler(nil)
	replay(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = w.Header()
		headers.Set("X-Example", "temporary")
		h.ServeHTTP(w, r)
	}), 1)
	if len(headers) != 0 {
		t.Fatal("idle connection retained response headers")
	}
}

func TestMixedRequestScopes(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	batch := newRequestScopes(parent)
	for i := range scopeSampleInterval + 1 {
		batch.serve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			_, lazy := ctx.(*requestScope)
			if lazy != (i%scopeSampleInterval == 0) {
				t.Fatalf("unexpected context mode on request %d", i)
			}
			if i == 0 {
				child, cancel := context.WithCancelCause(ctx)
				reason := errors.New("child stopped")
				cancel(reason)
				if context.Cause(child) != reason || ctx.Err() != nil {
					t.Fatal("child cancellation affected the request")
				}
			}
		}), nil, new(http.Request))
	}
}

func TestResetDropsOversizedHeaderMap(t *testing.T) {
	w := response{header: make(http.Header)}
	for i := range 65 {
		w.header["X-Test-"+strconv.Itoa(i)] = []string{"value"}
	}
	old := w.header
	w.reset()
	old.Set("X-Old", "detached")
	if w.header == nil || len(w.header) != 0 {
		t.Fatal("large header map was retained")
	}
}

func TestMonitoredRequestOwnership(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		const count = 96
		var retained []*http.Request
		var ids []string
		next := replayHandler(nil)
		handler := observe.New(observe.Options{}).HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := observe.RequestID(r.Context())
			if id == "" || id != w.Header().Get("X-Request-Id") || r.Context().Err() != nil {
				t.Fatal("missing live request metadata")
			}
			retained = append(retained, r)
			ids = append(ids, id)
			next.ServeHTTP(w, r)
		}))
		if wrapped {
			monitor := handler
			handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				parent := r.Context()
				monitor.ServeHTTP(w, r)
				if r.Context() != parent || observe.RequestID(parent) != "" || r.Pattern != "" {
					t.Fatal("monitor mutated middleware input")
				}
			})
		}
		replay(t, handler, count)
		if len(retained) != count {
			t.Fatalf("handled %d requests", len(retained))
		}
		for i, r := range retained {
			want := "73"
			if i%2 != 0 {
				want = "42"
			}
			if observe.RequestID(r.Context()) != ids[i] || r.Context().Err() != context.Canceled || r.PathValue("id") != want {
				t.Fatalf("retained request %d changed (wrapped=%v)", i, wrapped)
			}
		}
	}
}

func TestMonitoredLookupErrorOwnsClone(t *testing.T) {
	var kept *http.Request
	wantErr := errors.New("missing")
	route := respond.NewLookup("/items/{id}", func(context.Context, string) (string, error) {
		return "", wantErr
	}, func(w http.ResponseWriter, r *http.Request, err error) {
		if err != wantErr || r.PathValue("id") != "404" || r.URL.RawQuery != "q=one" {
			t.Error("incomplete error request")
		}
		kept = r
		r.Header["Accept"][0] = "private"
		r.URL.Path = "/changed"
		w.WriteHeader(404)
	})
	mux := http.NewServeMux()
	mux.Handle(route.Pattern, route)
	var index respond.LookupIndex
	index.Add(route)
	handler := observe.New(observe.Options{}).HTTP(security.Protect(respond.LookupMux{ServeMux: mux, Index: &index}))
	headers := learned(t)
	match, _ := headers.scan([]byte("GET /items/404?q=one HTTP/1.1\r\n" + publicHeaders))
	r := headers.request(match)
	w := response{header: make(http.Header)}
	scopes := newRequestScopes(t.Context())
	if !scopes.serve(handler, &w, r) || kept == nil || kept == r || w.status != 404 ||
		r.Header.Get("Accept") != "application/json" || r.URL.Path != "/items/404" {
		t.Fatal("error handler saw transport-owned state")
	}
	headers.release(r)
	if kept.URL.Path != "/changed" || kept.URL.RawQuery != "q=one" || kept.Context().Err() != context.Canceled ||
		observe.RequestID(kept.Context()) == "" || kept.Pattern != route.Pattern {
		t.Fatal("releasing the request changed the error handler's copy")
	}
}

func TestMeasureReceivesTransportCancellation(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	scopes := newRequestScopes(parent)
	var kept context.Context
	handler := observe.New(observe.Options{}).Measure(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		kept = r.Context()
		if kept.Err() != nil || observe.RequestID(kept) != "" {
			t.Fatal("unexpected metadata or early cancellation")
		}
		stop()
		if kept.Err() != context.Canceled {
			t.Fatal("transport cancellation lost")
		}
	}))
	scopes.serve(handler, &response{header: make(http.Header)}, new(http.Request))
	if kept == nil || kept.Err() != context.Canceled {
		t.Fatal("handler did not retain a canceled scope")
	}
}

func TestExhaustedScopesDetach(t *testing.T) {
	b := newRequestScopes(t.Context())
	b.input.Match.Route = &respond.Lookup{}
	b.input.Headers = &webpolicy.BufferedHeaders{}
	for _, n := range []int{initialMonitoredSlots, monitoredSlots, monitoredSlots} {
		for i := range n {
			ctx, cancel := b.begin()
			b.end(ctx, cancel)
			if got := len(b.monitored); got != n-i-1 {
				t.Fatalf("batch of %d after %d requests has %d slots left", n, i+1, got)
			}
		}
		if b.monitored != nil {
			t.Fatal("idle connection retains an exhausted monitored batch")
		}
	}
	b.input.Headers = nil
	for range scopeSlots {
		ctx, cancel := b.begin()
		b.end(ctx, cancel)
	}
	if b.unused != nil {
		t.Fatal("idle connection retains an exhausted batch")
	}
}
