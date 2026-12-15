package readhttp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestRetainedScopesAcrossBatches(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	var batch requestScopes
	var kept []context.Context
	for i := range scopeBatch * 4 {
		r := new(http.Request)
		batch.serve(parent, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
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
			if i == scopeBatch+1 {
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

func TestScopeCancellationTree(t *testing.T) {
	for _, force := range []bool{false, true} {
		parent, stop := context.WithCancel(context.Background())
		var batch requestScopes
		var child, request context.Context
		var done <-chan struct{}
		var release context.CancelFunc
		after := make(chan struct{})
		batch.serve(parent, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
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
	for range 100 {
		parent, cancel := context.WithCancel(context.Background())
		s := &requestScope{ctx: parent}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				<-start
				done := s.Done()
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
		s.finish()
		wg.Wait()
		cancel()
	}
}

func TestScopePanic(t *testing.T) {
	var batch requestScopes
	for range 2 {
		var ctx context.Context
		func() {
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Error("lost panic")
				}
			}()
			batch.serve(context.Background(), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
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
	var batch requestScopes
	for i := range scopeBatch + 1 {
		batch.serve(parent, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			_, lazy := ctx.(*requestScope)
			if lazy != (i%scopeBatch == 0) {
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
