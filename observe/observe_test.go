package observe_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com"
	"shanraq.com/cache"
	"shanraq.com/observe"
)

func monitor(logs io.Writer) *observe.Monitor {
	return observe.New(observe.Options{Logger: slog.New(slog.NewJSONHandler(logs, nil)), AccessLog: true})
}

func send(h http.Handler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("X-Request-ID", "untrusted")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRequestLogAndCache(t *testing.T) {
	var logs bytes.Buffer
	m := monitor(&logs)
	calls := 0
	mux := http.NewServeMux()
	cached := cache.HTTP(cache.NewMemory(8), cache.HTTPOptions{TTL: time.Minute})
	mux.Handle("GET /items/{id}", cached(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if id := observe.RequestID(r.Context()); id == "" || id != w.Header().Get("X-Request-ID") {
			t.Error("missing ID")
		}
		observe.Logger(r.Context()).Info("loading")
		w.Header().Set("Cache-Control", "public")
		io.WriteString(w, "ok")
	})))
	h := m.HTTP(mux)
	first := send(h, "/items/private-value?secret=private-query")
	second := send(h, "/items/private-value?secret=private-query")
	if calls != 1 || second.Header().Get("X-Cache") != "HIT" || first.Header().Get("X-Request-ID") == second.Header().Get("X-Request-ID") {
		t.Fatal(calls, first.Header(), second.Header())
	}
	for _, w := range []*httptest.ResponseRecorder{first, second} {
		id := w.Header().Get("X-Request-ID")
		if id == "" || !strings.Contains(logs.String(), id) {
			t.Fatal(logs.String())
		}
	}
	if strings.Contains(logs.String(), "private-") || strings.Contains(logs.String(), "untrusted") || !strings.Contains(logs.String(), `"route":"GET /items/{id}"`) {
		t.Fatal(logs.String())
	}
	s := m.Snapshot()
	if s.InFlight != 0 || s.Requests != 2 || s.Bytes != 4 || s.Status[2] != 2 {
		t.Fatal(s)
	}
}

func TestFailureCorrelation(t *testing.T) {
	var logs bytes.Buffer
	m := monitor(&logs)
	h := m.HTTP(shanraq.JSON(200, func(*http.Request) (int, error) { return 0, errors.New("sample failure") }))
	w := send(h, "/")
	if w.Code != 500 || strings.Contains(w.Body.String(), "sample failure") || !strings.Contains(logs.String(), "sample failure") || strings.Count(logs.String(), w.Header().Get("X-Request-ID")) != 2 {
		t.Fatal(w.Body, logs.String())
	}
}

func TestPanicBeforeAndAfterCommit(t *testing.T) {
	var logs bytes.Buffer
	m := monitor(&logs)
	h := m.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "private")
		switch r.URL.Path {
		case "/partial":
			io.WriteString(w, "part")
		case "/flush":
			_ = http.NewResponseController(w).Flush()
		case "/abort":
			panic(http.ErrAbortHandler)
		}
		panic("private details")
	}))
	w := send(h, "/")
	if w.Code != 500 || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-Request-ID") == "" || w.Body.String() != `{"error":"internal_error"}` || strings.Contains(logs.String(), "private") || !strings.Contains(logs.String(), "observe_test.go:") {
		t.Fatal(w, logs.String())
	}
	for _, path := range []string{"/partial", "/flush", "/abort"} {
		func() {
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Error("missing abort", path)
				}
			}()
			send(h, path)
		}()
	}
	s := m.Snapshot()
	if s.Panics != 3 || s.Aborted != 3 || s.InFlight != 0 || s.Status[2] != 2 || s.Status[5] != 1 || s.Status[0] != 1 {
		t.Fatal(s)
	}
}

type interimWriter struct{ *httptest.ResponseRecorder }

func (w interimWriter) WriteHeader(status int) {
	if status != 103 {
		w.ResponseRecorder.WriteHeader(status)
	}
}

func TestStreamAndInformationalStatus(t *testing.T) {
	var logs bytes.Buffer
	m := monitor(&logs)
	w := interimWriter{httptest.NewRecorder()}
	h := m.Measure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Flusher); !ok {
			t.Error("lost flusher")
		}
		if _, ok := w.(http.Hijacker); ok {
			t.Error("unexpected hijacker")
		}
		w.WriteHeader(103)
		w.WriteHeader(404)
		io.Copy(w, io.LimitReader(strings.NewReader("sample"), 6))
		w.(http.Flusher).Flush()
	}))
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	s := m.Snapshot()
	if !w.Flushed || s.Bytes != 6 || s.Status[4] != 1 || w.Header().Get("X-Request-ID") != "" || logs.Len() != 0 {
		t.Fatal(s, w, logs.String())
	}
}

func TestMetricsAndConcurrency(t *testing.T) {
	m := observe.New(observe.Options{})
	release := make(chan struct{})
	var started, done sync.WaitGroup
	h := m.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Done()
		<-release
		w.WriteHeader(204)
	}))
	started.Add(64)
	for range 64 {
		done.Go(func() { send(h, "/private") })
	}
	started.Wait()
	if m.Snapshot().InFlight != 64 {
		t.Error("active requests")
	}
	close(release)
	for range 5 {
		send(http.HandlerFunc(m.Metrics), "/metrics")
	}
	done.Wait()
	w := send(http.HandlerFunc(m.Metrics), "/metrics")
	body := w.Body.String()
	for _, part := range []string{
		`shanraq_http_requests_total{class="2xx"} 64`,
		"shanraq_http_in_flight 0",
		`shanraq_http_request_duration_seconds_bucket{le="+Inf"} 64`,
		"shanraq_http_request_duration_seconds_count 64\n",
	} {
		if !strings.Contains(body, part) {
			t.Error(body)
		}
	}
	if strings.Contains(body, "private") || !strings.Contains(w.Header().Get("Content-Type"), "version=0.0.4") {
		t.Fatal(w.Header(), body)
	}
}

func TestReadiness(t *testing.T) {
	if send(http.HandlerFunc(observe.Health), "/healthz").Code != 200 {
		t.Fatal("liveness")
	}
	for _, check := range []func(context.Context) error{
		func(context.Context) error { return errors.New("private") },
		func(context.Context) error { panic("private") },
	} {
		w := send(observe.Ready(time.Second, check), "/readyz")
		if w.Code != 503 || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		h := observe.Ready(time.Second, func(context.Context) error {
			calls.Add(1)
			<-release
			return nil
		})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if w := send(h, "/readyz"); w.Code != 503 {
					t.Error(w.Code)
				}
			})
		}
		wg.Wait()
		if w := send(h, "/readyz"); w.Code != 503 || calls.Load() != 1 {
			t.Fatal(w.Code, calls.Load())
		}
		close(release)
		synctest.Wait()
		if w := send(h, "/readyz"); w.Code != 200 || calls.Load() != 2 {
			t.Fatal(w.Code, calls.Load())
		}
	})
}

func TestRequestMetadataLifetime(t *testing.T) {
	type key struct{}
	parent, cancel := context.WithCancelCause(context.WithValue(t.Context(), key{}, "parent"))
	defer cancel(nil)
	var child context.Context
	r := httptest.NewRequestWithContext(parent, "GET", "/", nil)
	w := httptest.NewRecorder()
	monitor(io.Discard).HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		child = r.Context()
		id := observe.RequestID(child)
		if id == "" || child.Value(key{}) != "parent" || id != w.Header().Get("X-Request-ID") {
			t.Fatal("missing metadata")
		}
		w.Header()["X-Request-Id"][0] = "changed"
		if observe.RequestID(child) != id {
			t.Fatal("mutable request ID")
		}
	})).ServeHTTP(w, r)
	cause := errors.New("shutdown")
	cancel(cause)
	if context.Cause(child) != cause || child.Err() != context.Canceled || observe.RequestID(parent) != "" {
		t.Fatal("lost cancellation or modified parent")
	}
}
