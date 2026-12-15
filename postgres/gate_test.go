package postgres_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/postgres"
)

func TestGateConfiguration(t *testing.T) {
	for _, c := range [][3]int{{0, 0, 0}, {-1, 1, 1}, {1, -1, 1}, {1, 0, 1}, {1, 1, 0}, {1, 1, -1}} {
		if _, err := postgres.NewGate(c[0], c[1], time.Duration(c[2])); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
}

func TestGateQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, err := postgres.NewGate(1, 1, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		release := make(chan struct{})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		done := make(chan error, 1)
		go func() { done <- g.Do(ctx, func() error { <-release; return nil }) }()
		synctest.Wait()
		unexpected := func() error { t.Error("unexpected admission"); return nil }
		result := make(chan error, 1)
		canceled, cancel := context.WithCancel(ctx)
		go func() { result <- g.Do(canceled, unexpected) }()
		synctest.Wait()
		if s := g.Stats(); s.Active != 1 || s.Waiting != 1 {
			t.Fatal(s)
		}
		if err := g.Do(ctx, unexpected); err != postgres.ErrBusy {
			t.Fatal(err)
		}
		cancel()
		if err := <-result; err != context.Canceled {
			t.Fatal(err)
		}
		if err := g.Do(canceled, unexpected); err != context.Canceled {
			t.Fatal(err)
		}
		if err := g.Do(ctx, unexpected); err != postgres.ErrBusy {
			t.Fatal(err)
		}
		short, stop := context.WithTimeout(ctx, time.Millisecond)
		defer stop()
		if err := g.Do(short, unexpected); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		sentinel := errors.New("work failed")
		go func() { result <- g.Do(ctx, func() error { return sentinel }) }()
		synctest.Wait()
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := <-result; err != sentinel {
			t.Fatal(err)
		}
		if s := g.Stats(); s != (postgres.GateStats{Rejected: 1, Expired: 1}) {
			t.Fatal(s)
		}
	})
}

func TestGateHTTP(t *testing.T) {
	g, err := postgres.NewGate(1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	handler := g.HTTP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) }))
	serve := func(ctx context.Context) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/", nil))
		return w
	}
	ctx := t.Context()
	func() {
		defer func() {
			if recover() != "stop" {
				t.Fatal("panic not propagated")
			}
		}()
		_ = g.Do(ctx, func() error {
			w := serve(ctx)
			if w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w)
			}
			panic("stop")
		})
	}()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if serve(canceled).Code != 408 || serve(ctx).Code != 201 || g.Stats().Active != 0 {
		t.Fatal(g.Stats())
	}
}

func TestGateConcurrent(t *testing.T) {
	g, err := postgres.NewGate(4, 64, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var n atomic.Int64
	for range 64 {
		wg.Go(func() {
			for range 100 {
				if err := g.Do(t.Context(), func() error {
					if n.Add(1) > 4 {
						t.Error("limit exceeded")
					}
					n.Add(-1)
					return nil
				}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if s := g.Stats(); s != (postgres.GateStats{}) {
		t.Fatal(s)
	}
}
