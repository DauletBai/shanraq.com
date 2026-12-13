package observe_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"shanraq.com/observe"
)

func TestReadinessDuringShutdown(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	started := make(chan struct{}, 2)
	cancelled := make(chan struct{}, 2)
	h := observe.ReadyUntil(ctx, time.Minute, func(check context.Context) error {
		started <- struct{}{}
		<-check.Done()
		cancelled <- struct{}{}
		return check.Err()
	})
	check := func() int {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/readyz", nil))
		return w.Code
	}
	result := make(chan int, 1)
	go func() { result <- check() }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("probe did not start")
	}
	stop()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("check was not cancelled")
	}
	if <-result != 503 || check() != 503 || len(started) != 0 {
		t.Fatal("readiness during shutdown")
	}
}
