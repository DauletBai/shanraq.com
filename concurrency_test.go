package shanraq_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"

	"shanraq.com"
)

func TestConcurrencyLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const slots = 8
		limit := shanraq.LimitConcurrency(slots)
		release := make(chan struct{})
		h := limit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release
			w.WriteHeader(http.StatusNoContent)
		}))
		other := limit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		}))
		request := func(h http.Handler) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			return w
		}
		var wg sync.WaitGroup
		for range slots {
			wg.Go(func() {
				if w := request(h); w.Code != 204 {
					t.Error(w.Code)
				}
			})
		}
		synctest.Wait()
		for range 128 {
			wg.Go(func() {
				w := request(other)
				if w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != `{"error":"service_unavailable"}` {
					t.Error(w)
				}
			})
		}
		synctest.Wait()
		close(release)
		wg.Wait()
		if w := request(other); w.Code != 202 {
			t.Error(w)
		}
	})
}

func TestConcurrencyLimitPanic(t *testing.T) {
	expectPanic := func(f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("expected panic")
			}
		}()
		f()
	}
	expectPanic(func() { shanraq.LimitConcurrency(0) })
	limit := shanraq.LimitConcurrency(1)
	expectPanic(func() { limit(nil) })
	h := limit(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("stop") }))
	r := httptest.NewRequest("GET", "/", nil)
	expectPanic(func() { h.ServeHTTP(httptest.NewRecorder(), r) })
	w := httptest.NewRecorder()
	limit(http.NotFoundHandler()).ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("panic leaked capacity")
	}
}
