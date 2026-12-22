package shanraq

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// One blocked lookup owns the only slot. Neither the fast path, a cookie
// handoff on the same socket, nor a separate ordinary route can bypass it.
func TestAdaptiveNativeHandoff(t *testing.T) {
	limit := NewAdaptiveLimit(AdaptiveOptions{Min: 1, Max: 1, Target: time.Second})
	mux := new(Mux)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	GetBoundedJSONWithLimit(mux, "/hold", limit, func(ctx context.Context, _ string) (string, error) {
		close(entered)
		<-release
		return "done", nil
	})
	GetBoundedJSONWithLimit(mux, "/items/{id}", limit, func(ctx context.Context, id string) (string, error) {
		if ctx.Value(http.ServerContextKey) != nil {
			return "standard-" + id, nil
		}
		return "native-" + id, nil
	})
	mux.Handle("GET /other", limit.HTTP(http.NotFoundHandler()))
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	_, addr := startNative(t, mux, nil, 0)
	const cookie = "GET /items/42" + nativeHost + "Cookie: test=yes\r\n\r\n"
	const head = "HEAD /items/42" + nativeHost + "\r\n"
	c, br := sendNative(t, addr, nativeGet)
	nativeReply(t, br, "GET", 200, `"native-42"`)
	_, held := sendNative(t, addr, "GET /hold"+nativeHost+"\r\n")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("lookup did not start")
	}
	if _, err := io.WriteString(c, nativeGet+head+cookie+nativeGet+"GET /other"+nativeHost+"\r\nGET /ready"+nativeHost+"\r\n"); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "HEAD", "GET", "GET", "GET"} {
		checkBusyReply(t, br, method)
	}
	nativeReply(t, br, "GET", 204, "")
	if s := limit.Stats(); s.Rejected != 5 || s.Active != 1 || s.Waiting != 0 {
		t.Fatal(s)
	}
	unblock()
	nativeReply(t, held, "GET", 200, `"done"`)
	if _, err := io.WriteString(c, nativeGet); err != nil {
		t.Fatal(err)
	}
	nativeReply(t, br, "GET", 200, `"standard-42"`)
	if s := limit.Stats(); s.Active != 0 || s.Rejected != 5 {
		t.Fatal(s)
	}
}

func checkBusyReply(t *testing.T, br *bufio.Reader, method string) {
	t.Helper()
	resp, err := http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	want := `{"error":"service_unavailable"}`
	if method == "HEAD" {
		want = ""
	}
	h := resp.Header
	if err != nil || resp.StatusCode != 503 || string(body) != want || resp.Close ||
		h.Get("Retry-After") != "1" || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Request-Id") == "" || h.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("%s: %s %q %v: %v", method, resp.Status, body, h, err)
	}
}

func TestAdaptiveNativeCloseCancelsQueue(t *testing.T) {
	limit := NewAdaptiveLimit(AdaptiveOptions{
		Min: 1, Max: 2, Target: time.Second, Queue: 1, MaxWait: time.Minute,
	})
	// Hold the budget outside the listener so closing it cannot grant
	// capacity to a waiter before its cancellation is observed.
	slot, ok := limit.admit(nil, t.Context())
	if !ok {
		t.Fatal("missing initial slot")
	}
	defer slot.release(limit, t.Context())
	mux := new(Mux)
	GetBoundedJSONWithLimit(mux, "/items/{id}", limit, func(context.Context, string) (string, error) {
		t.Error("canceled callback ran")
		return "", nil
	})
	s, addr := startNative(t, mux, nil, 0)
	sendNative(t, addr, nativeGet)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for limit.Stats().Waiting != 1 {
		if ctx.Err() != nil {
			t.Fatal("lookup did not enter the queue")
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if got := limit.Stats(); got != (AdaptiveStats{Limit: 1, Active: 1}) {
		t.Fatal(got)
	}
}
