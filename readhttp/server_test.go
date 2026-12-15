package readhttp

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
)

func start(t *testing.T, h http.Handler) (*Server, func() net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Handler: h}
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
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: a\r\nX: "+strings.Repeat("x", headerLimit)+"\r\n\r\n")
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
			w.Write(make([]byte, bodyLimit+1))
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
	s := Server{Handler: http.NotFoundHandler()}
	if s.Serve(publicListener{}) == nil {
		t.Error("accepted wildcard listener")
	}
}
