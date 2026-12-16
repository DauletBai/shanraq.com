package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSuperviseRejectsUnsafeSettings(t *testing.T) {
	for _, args := range []string{"-listen 0.0.0.0:8010", "-listen localhost:80", "-host /", "-release bad/id", "-interval 0", "-replicas 0", "-replicas 33", "-max-restarts -1", "-backoff 1m"} {
		flags := append([]string{"-host", "app.example.com", "-release", "v1"}, strings.Fields(args)...)
		if err := runSupervise(t.Context(), append(flags, "server"), io.Discard); err == nil || strings.Contains(err.Error(), "absolute path") {
			t.Fatalf("invalid configuration reached binary lookup: %s, %v", args, err)
		}
	}
}

func TestSupervisePool(t *testing.T) {
	var p replicaPool
	call := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequest(method, "http://app.example.com/path?q=1", nil))
		return w
	}
	if w := call("GET"); w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatal(w)
	}
	var requests atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "POST" {
			close(started)
			<-finish
			w.WriteHeader(500)
			return
		}
		io.WriteString(w, "A")
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host != "app.example.com" || r.RequestURI != "/path?q=1" {
			t.Error(r.Host, r.RequestURI)
		}
		io.WriteString(w, "B")
	}))
	defer b.Close()
	first := replicaProxy(a.Listener.Addr().String(), a.Client().Transport)
	second := replicaProxy(b.Listener.Addr().String(), b.Client().Transport)
	p.change(first, true)
	p.change(second, true)
	for _, want := range []string{"A", "B", "A", "B"} {
		if got := call("GET").Body.String(); got != want {
			t.Fatal(got)
		}
	}
	result := make(chan int, 1)
	go func() { result <- call("POST").Code }()
	<-started
	p.change(first, false)
	got := call("GET").Body.String()
	close(finish)
	if code := <-result; code != 500 || got != "B" || requests.Load() != 6 {
		t.Fatal(code, got, requests.Load())
	}
	p.change(second, false)
	if call("GET").Code != 503 {
		t.Fatal("empty pool accepted a request")
	}
}

func TestSuperviseMonitor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	path := make(chan string)
	response := make(chan int)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case path <- r.URL.Path:
		case <-ctx.Done():
			return
		}
		select {
		case status := <-response:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Shanraq-Release", "v1")
			w.WriteHeader(status)
			io.WriteString(w, `{"status":"ok"}`)
		case <-ctx.Done():
		}
	}))
	defer backend.Close()
	defer cancel()
	s := supervisor{interval: time.Millisecond, host: "app.example.com", release: "v1"}
	done := make(chan error, 1)
	go func() {
		_, err := s.monitor(ctx, backend.Listener.Addr().String(), slog.New(slog.DiscardHandler), 0)
		done <- err
	}()
	probe := func(endpoint string, status int, admitted bool) {
		t.Helper()
		select {
		case name := <-path:
			live := s.pool.live.Load()
			if name != endpoint || (live != nil && len(*live) > 0) != admitted {
				t.Fatalf("unexpected %s, expected %s with admitted=%v", name, endpoint, admitted)
			}
			select {
			case response <- status:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for range 2 {
		for range 2 {
			probe("/healthz", 200, false)
			probe("/readyz", 200, false)
		}
		probe("/healthz", 200, true)
		probe("/readyz", 503, true)
		for range 4 {
			probe("/healthz", 200, false)
			probe("/readyz", 503, false)
		}
	}
	for range 2 {
		probe("/healthz", 503, false)
	}
	probe("/healthz", 200, false)
	probe("/readyz", 503, false)
	for range 3 {
		probe("/healthz", 503, false)
	}
	if err := <-done; err == nil || err.Error() != "/healthz HTTP 503" {
		t.Fatal(err)
	}
}

func TestSuperviseBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var out strings.Builder
	err := runSupervise(ctx, []string{"-host", "app.example.com", "-release", "v1", "-listen", "127.0.0.1:0", "-replicas", "1", "-max-restarts", "2", "-backoff", "10ms", t.TempDir() + "/missing"}, &out)
	if err == nil || out.Len() != 0 {
		t.Fatal("missing binary created a listener")
	}
	s := supervisor{binary: t.TempDir() + "/missing", maxRestarts: 2, backoff: time.Millisecond}
	s.watchSlot(ctx, ctx, slog.New(slog.NewJSONHandler(&out, nil)), 0)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || strings.Count(out.String(), "replica restarting") != 2 || !strings.Contains(out.String(), "replica quarantined") || !strings.Contains(out.String(), `"delay":"2ms"`) {
		t.Fatal(out.String())
	}
}
