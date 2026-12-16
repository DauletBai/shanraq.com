package shanraq_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com"
)

func TestAdaptiveWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{Min: 1, Max: 3, Target: time.Millisecond})
		window := func(workers int, delay time.Duration, want int) {
			t.Helper()
			h := a.HTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(delay) }))
			for range 32 / workers {
				var wg sync.WaitGroup
				for range workers {
					wg.Go(func() { h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)) })
				}
				wg.Wait()
			}
			if s := a.Stats(); s.Limit != want || s.Active != 0 || s.Rejected != 0 {
				t.Fatalf("want %d slots, got %+v", want, s)
			}
		}
		window(1, time.Microsecond, 2)
		window(1, time.Microsecond, 2) // Low demand should not raise the limit.
		window(2, time.Microsecond, 3)
		window(2, 2*time.Millisecond, 2)
		window(2, 2*time.Millisecond, 1)
		window(1, 2*time.Millisecond, 1)
		window(1, time.Microsecond, 2)
	})
}

func TestAdaptiveWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{Min: 1, Max: 1, Target: time.Second, Queue: 2, MaxWait: time.Second})
		hold := make(chan struct{})
		var wg sync.WaitGroup
		entered := make(chan string, 6)
		h := a.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			entered <- r.URL.Path
			if r.URL.Path == "/hold" {
				<-hold
			}
			w.WriteHeader(204)
		}))
		request := func(ctx context.Context, path string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			wg.Go(func() { h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", path, nil)) })
			synctest.Wait()
			return w
		}
		ctx := t.Context()
		request(ctx, "/hold")
		timeout := request(ctx, "/timeout")
		cancelCtx, cancel := context.WithCancel(ctx)
		request(cancelCtx, "/cancel")
		if w := request(ctx, "/full"); w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != `{"error":"service_unavailable"}` {
			t.Fatal(w)
		}
		cancel()
		synctest.Wait()
		if s := a.Stats(); s.Waiting != 1 || s.Active != 1 || s.Rejected != 1 || s.Expired != 0 {
			t.Fatal(s)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if s := a.Stats(); s.Waiting != 0 || s.Expired != 1 || timeout.Code != http.StatusServiceUnavailable {
			t.Fatal(s)
		}
		request(ctx, "/first")
		request(ctx, "/second")
		close(hold)
		wg.Wait()
		close(entered)
		for _, path := range []string{"/hold", "/first", "/second"} {
			if got := <-entered; got != path {
				t.Fatalf("got %s, want %s", got, path)
			}
		}
		if len(entered) != 0 || a.Stats().Active != 0 {
			t.Fatal("leaked admission")
		}
	})
}

func TestAdaptiveValidationAndPanic(t *testing.T) {
	expectPanic := func(fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("expected panic")
			}
		}()
		fn()
	}
	opts := shanraq.AdaptiveOptions{Min: 1, Max: 2, Target: time.Second}
	for _, bad := range []shanraq.AdaptiveOptions{
		{}, {Min: 2, Max: 1, Target: time.Second}, {Min: 1, Max: 2}, {Min: 1, Max: 2, Queue: 1, Target: time.Second}, {Min: 1, Max: 2, MaxWait: time.Second, Target: time.Second},
	} {
		expectPanic(func() { shanraq.NewAdaptiveLimit(bad) })
	}
	a := shanraq.NewAdaptiveLimit(opts)
	expectPanic(func() { a.HTTP(nil) })
	h := a.HTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("handler") }))
	expectPanic(func() { h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)) })
	if a.Stats().Active != 0 {
		t.Fatal("panic leaked capacity")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/", nil))
}
