package readhttp_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

func start(t *testing.T, h http.Handler) (*readhttp.Server, func() net.Conn) {
	t.Helper()
	return startServer(t, &readhttp.Server{Handler: h})
}

func startServer(t *testing.T, s *readhttp.Server) (*readhttp.Server, func() net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	t.Cleanup(func() {
		s.Close()
		ln.Close()
		select {
		case err := <-done:
			if !errors.Is(err, http.ErrServerClosed) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Serve did not stop")
		}
	})
	return s, func() net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err = c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		return c
	}
}

func receive(t *testing.T, b *bufio.Reader, method string) (*http.Response, string) {
	t.Helper()
	resp, err := http.ReadResponse(b, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

func TestPersistentConnection(t *testing.T) {
	contexts := make(chan context.Context, 3)
	json := shanraq.JSON(200, func(r *http.Request) (string, error) {
		contexts <- r.Context()
		return r.URL.Path, nil
	})
	_, dial := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			w.Header().Set("X-Test", "first")
		}
		json.ServeHTTP(w, r)
	}))
	c := dial()
	br := bufio.NewReader(c)
	io.WriteString(c, "GET /first HTTP/1.1\r\nHost: local\r\n\r\nHEAD /second HTTP/1.1\r\nHost: local\r\n\r\nGET /last HTTP/1.1\r\nHost: local\r\nConnection: close\r\n\r\n")
	for i, tc := range []struct {
		method, body, custom string
		size                 int64
	}{
		{"GET", "\"/first\"", "first", 8}, {"HEAD", "", "", 9}, {"GET", "\"/last\"", "", 7},
	} {
		resp, body := receive(t, br, tc.method)
		if resp.StatusCode != 200 || resp.ContentLength != tc.size || resp.Close != (i == 2) || body != tc.body ||
			resp.Header.Get("X-Test") != tc.custom || resp.Header.Get("Content-Type") != "application/json" ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Date") == "" {
			t.Fatalf("%d: %+v %q", i, resp, body)
		}
		if ctx := <-contexts; ctx.Err() != context.Canceled {
			t.Error("request context remains active")
		}
	}
}

func TestMonitoredLookupKeepAlive(t *testing.T) {
	var mux shanraq.Mux
	contexts := make(chan context.Context, 8)
	ordinary := make(chan *http.Request, 2)
	shanraq.GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		contexts <- ctx
		if id == "missing" {
			return "", &shanraq.Problem{Status: 404, Code: "missing"}
		}
		return id, nil
	})
	mux.HandleFunc("GET /items/inspect", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Header.Get("Accept")+" "+r.Header.Get("Cookie"))
		r.Header.Set("Accept", "changed")
		ordinary <- r
	})
	h := shanraq.Handler(config.HTTP{Production: true, AllowedHosts: []string{"local"}}, &mux)
	_, dial := start(t, h)
	c := dial()
	br := bufio.NewReader(c)
	ids := make(map[string]bool)
	var retained []*http.Request
	for _, tc := range []struct {
		method, target, host, extra string
		status                      int
		body                        string
	}{
		{"GET", "first", "local", "", 200, `"first"`},
		{"HEAD", "next?private=1", "local", "", 200, ""},
		{"GET", "missing", "local", "", 404, `{"error":"missing"}`},
		{"GET", "wrong", "other", "", 421, `{"error":"invalid_host"}`},
		{"GET", "inspect?keep=1", "local", "", 200, "text/plain "},
		{"GET", "later", "local", "", 200, `"later"`},
		{"GET", "inspect", "local", "Cookie: user=guest\r\n", 200, "text/plain user=guest"},
		{"GET", "final", "local", "", 200, `"final"`},
	} {
		wire := tc.method + " /items/" + tc.target + " HTTP/1.1\r\nHost: " + tc.host + "\r\nAccept: text/plain\r\n" + tc.extra + "\r\n"
		if _, err := io.WriteString(c, wire); err != nil {
			t.Fatal(err)
		}
		resp, body := receive(t, br, tc.method)
		id := resp.Header.Get("X-Request-Id")
		if resp.StatusCode != tc.status || body != tc.body || id == "" || ids[id] || resp.Header.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s: %d %q %v", tc.target, resp.StatusCode, body, resp.Header)
		}
		ids[id] = true
		if tc.status == 421 {
			continue
		}
		if strings.HasPrefix(tc.target, "inspect") {
			if len(ordinary) != 1 {
				t.Fatal("expected one ordinary handler call")
			}
			r := <-ordinary
			if r.RequestURI != "/items/"+tc.target || observe.RequestID(r.Context()) != id {
				t.Fatal("wrong fallback request")
			}
			retained = append(retained, r)
		} else {
			if len(contexts) != 1 {
				t.Fatal("expected one lookup")
			}
			if ctx := <-contexts; ctx.Err() != context.Canceled || observe.RequestID(ctx) != id {
				t.Fatal("wrong lookup context")
			}
		}
	}
	if len(contexts) != 0 || retained[0] == retained[1] || retained[0].URL.RawQuery != "keep=1" ||
		retained[0].Header.Get("Accept") != "changed" || retained[0].Header.Get("Cookie") != "" {
		t.Fatal("a callback ran twice or a later request changed retained data")
	}
}

func TestUnsupportedRequests(t *testing.T) {
	var calls atomic.Int32
	_, dial := start(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	for _, req := range []string{"POST / HTTP/1.1\r\nHost: a", "GET / HTTP/1.0\r\nHost: a", "GET / HTTP/1.1", "GET / HTTP/1.1\r\nHost: a b", "GET http://local/ HTTP/1.1\r\nHost: local",
		"GET / HTTP/1.1\r\nHost: a\r\nContent-Length: 2", "GET / HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked",
		"GET / HTTP/1.1\r\nHost: a\r\nExpect: 100-continue", "GET / HTTP/1.1\r\nHost: a\r\nUpgrade: websocket"} {
		c := dial()
		io.WriteString(c, req+"\r\n\r\n")
		resp, _ := receive(t, bufio.NewReader(c), "GET")
		if resp.StatusCode != 400 || !resp.Close {
			t.Errorf("accepted %q", req)
		}
	}
	c := dial()
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: a\r\nX: "+strings.Repeat("x", 16<<10)+"\r\n\r\n")
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("header limit: %d %v", n, err)
	}
	if calls.Load() != 0 {
		t.Error("unsupported request reached handler")
	}
}

func TestResponseFraming(t *testing.T) {
	_, dial := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			w.Write(make([]byte, 1<<20+1))
		case "/stream":
			w.Header().Set("Transfer-Encoding", "chunked")
		case "/empty":
			w.WriteHeader(204)
			w.Write([]byte("ignored"))
		case "/panic":
			panic(http.ErrAbortHandler)
		default:
			w.Header().Set("Connection", "close")
			w.Header().Set("Content-Length", "200")
			w.Header().Set("X-Test", "before")
			w.WriteHeader(201)
			w.Header().Set("X-Test", "after")
			w.WriteHeader(500)
			io.WriteString(w, "ok")
		}
	}))
	for _, path := range []string{"/panic", "/large", "/stream", "/empty", "/ok"} {
		c := dial()
		io.WriteString(c, "GET "+path+" HTTP/1.1\r\nHost: a\r\n\r\n")
		b := bufio.NewReader(c)
		if path == "/panic" {
			if _, err := b.ReadByte(); err != io.EOF {
				t.Fatal(err)
			}
			continue
		}
		r, body := receive(t, b, "GET")
		switch path {
		case "/empty":
			if r.StatusCode != 204 || r.Header.Get("Content-Length") != "" || body != "" {
				t.Error(r)
			}
		case "/ok":
			if r.StatusCode != 201 || r.Header.Get("X-Test") != "before" || !r.Close || body != "ok" {
				t.Error(r, body)
			}
		default:
			if r.StatusCode != 500 || !r.Close || body != "" {
				t.Error(r)
			}
		}
	}
}

func TestCloseCancelsRequest(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	s, dial := start(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	c := dial()
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: a\r\n\r\n")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not start")
	}
	s.Close()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not canceled")
	}
}

type publicListener struct{ net.Listener }

func (publicListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4zero} }
func TestRejectPublicListener(t *testing.T) {
	s := readhttp.Server{Handler: http.NotFoundHandler()}
	if s.Serve(publicListener{}) == nil {
		t.Error("accepted wildcard listener")
	}
}

const get = "GET / HTTP/1.1\r\nHost: local\r\n\r\n"

func expectClosed(t *testing.T, c net.Conn) {
	t.Helper()
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected closed connection, got %d bytes, %v", n, err)
	}
}

func TestShutdownDrainsOneResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, dial := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/wait" {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				t.Error("active request canceled during drain")
				return
			}
		}
		io.WriteString(w, "complete")
	}))
	idle, partial, active := dial(), dial(), dial()
	for _, c := range []net.Conn{idle, partial} {
		io.WriteString(c, get)
		receive(t, bufio.NewReader(c), "GET")
	}
	io.WriteString(partial, "GET / HTTP/1.1\r\nHo")
	io.WriteString(active, "GET /wait HTTP/1.1\r\nHost: local\r\n\r\n"+get)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- s.Shutdown(ctx) }()
	}
	expectClosed(t, idle)
	expectClosed(t, partial)
	select {
	case err := <-done:
		t.Fatalf("early Shutdown: %v", err)
	default:
	}
	close(release)
	resp, body := receive(t, bufio.NewReader(active), "GET")
	if !resp.Close || body != "complete" {
		t.Fatalf("incomplete drain: %v %q", resp, body)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("dispatched a pipelined request during shutdown")
	}
}

func TestShutdownTimeoutAndForce(t *testing.T) {
	started := make(chan context.Context, 1)
	s, dial := start(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started <- r.Context()
		<-r.Context().Done()
	}))
	c := dial()
	io.WriteString(c, get)
	select {
	case request := <-started:
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		if err := s.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) || request.Err() != nil {
			t.Fatalf("shutdown=%v request=%v", err, request.Err())
		}
		s.Close()
		expectClosed(t, c)
		wait, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if err := s.Shutdown(wait); err != nil || !errors.Is(request.Err(), context.Canceled) {
			t.Fatalf("shutdown=%v request=%v", err, request.Err())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not start")
	}
}

func TestConnectionLimit(t *testing.T) {
	_, dial := startServer(t, &readhttp.Server{Handler: http.NotFoundHandler(), MaxConnections: 1})
	first := dial()
	br := bufio.NewReader(first)
	io.WriteString(first, get)
	receive(t, br, "GET")
	expectClosed(t, dial())
	io.WriteString(first, get)
	receive(t, br, "GET")
}

func TestShutdownBeforeServe(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := &readhttp.Server{Handler: http.NotFoundHandler(), MaxConnections: -1}
	if err := s.Serve(ln); err == nil {
		t.Fatal("accepted negative connection limit")
	}
	s.MaxConnections = 1
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Serve(ln); err != http.ErrServerClosed {
		t.Fatal(err)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatal("listener left open")
	}
}
