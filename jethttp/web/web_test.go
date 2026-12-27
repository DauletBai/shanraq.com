package web

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestWebsiteTransport(t *testing.T) {
	routes := new(Routes)
	routes.Missing = func(w *Response, r *Request) {
		if r.URL.Path == "/admin/" {
			w.WriteHeader(204)
			return
		}
		Error(w, "missing", 404)
	}
	routes.Handle("GET /asset", Asset("text/plain", []byte("asset")))
	routes.Handle("GET /stream", func(w *Response, r *Request) {
		if _, err := w.Stream(strings.NewReader("content"), 7); err != nil {
			t.Error(err)
		}
	})
	routes.Handle("POST /save/{id}", func(w *Response, r *Request) {
		if r.ID == "" || r.Context().Err() != nil || r.Param != "42" || !bytes.Equal(r.Body, []byte("abc")) {
			t.Error("lost request data")
		}
		w.WriteHeader(201)
		w.Write([]byte("saved"))
	})
	srv, err := New([]string{"site.test"}, 3, routes.Compile())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	}()
	exchange := func(request string) string {
		t.Helper()
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err = io.WriteString(c, request); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const prefix = " HTTP/1.1\r\nHost: site.test\r\n"
	const closeConn = "Connection: close\r\n\r\n"
	for path, code := range map[string]string{"/admin/": "204", "//": "400", "/admin//": "400", "/../": "400", "/a/%2f/": "400"} {
		if got := exchange("GET " + path + prefix + closeConn); !strings.HasPrefix(got, "HTTP/1.1 "+code+" ") {
			t.Errorf("%s: %s", path, got)
		}
	}
	reply := exchange("HEAD /asset" + prefix + "\r\nPOST /save/42" + prefix + "Content-Length: 3\r\n\r\nabcGET /stream" + prefix + closeConn)
	for _, match := range []string{"Content-Length: 5\r\n\r\nHTTP/1.1 201", "savedHTTP/1.1 200", "Content-Length: 7\r\n\r\ncontent"} {
		if !strings.Contains(reply, match) {
			t.Fatalf("bad pipeline %q", reply)
		}
	}
	for _, bad := range []string{"Content-Length: 4", "Content-Length: 1\r\ncontent-length: 1", "Content-Length: -1", "Transfer-Encoding: chunked", "Host: site.test", "Upgrade: websocket"} {
		got := exchange("POST /save/42" + prefix + bad + "\r\n" + closeConn)
		if !strings.HasPrefix(got, "HTTP/1.1 400 ") {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := exchange("GET /asset HTTP/1.1\r\nHost: other.test\r\n" + closeConn); !strings.HasPrefix(got, "HTTP/1.1 421 ") {
		t.Error(got)
	}
	if got := exchange("POST /asset" + prefix + closeConn); !strings.Contains(got, "Allow: GET, HEAD\r\n") {
		t.Error(got)
	}
}

func TestWebsiteResponseFraming(t *testing.T) {
	for _, field := range []string{"Content-Length", "Transfer-Encoding", "Connection", "X-Test", "X-Bad\nKey"} {
		var b bytes.Buffer
		w := NewResponse("test")
		w.out = &b
		v := "1"
		if field == "X-Test" {
			v = "one\r\nextra: two"
		}
		w.Header().Set(field, v)
		if w.send() == nil || b.Len() != 0 {
			t.Error(field)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestBufferedSendFailure(t *testing.T) {
	for _, head := range []bool{true, false} {
		w := NewResponse("test")
		w.head = head
		w.out = shortWriter{}
		w.Write([]byte("body"))
		if err := w.send(); !errors.Is(err, io.ErrShortWrite) || !w.Failed() {
			t.Fatal(head, err)
		}
	}
	w := NewResponse("test")
	var dst bytes.Buffer
	w.out = &dst
	clear(w.Header())
	// The user field and status line fit. The final framing does not.
	w.Header().Set("X-Test", strings.Repeat("a", maxResponseHeader-80))
	if err := w.send(); err != io.ErrShortWrite || dst.Len() != 0 {
		t.Fatal(err, dst.Len())
	}
}

func TestPermanentRedirectOnWire(t *testing.T) {
	var wire bytes.Buffer
	w := NewResponse("redirect")
	w.out = &wire
	Redirect(w, "/products/1-tea", 301)
	if err := w.send(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(wire.String(), "HTTP/1.1 301 Moved Permanently\r\n") ||
		!strings.Contains(wire.String(), "\r\nLocation: /products/1-tea\r\n") {
		t.Fatal(wire.String())
	}
}

func TestBrowserListenerOptions(t *testing.T) {
	for _, timeout := range []time.Duration{0, 4 * time.Minute, -time.Second} {
		opts := Options{Hosts: []string{"studio.test"}, MaxConnections: 2, RequestTimeout: timeout}
		srv, err := NewWithOptions(opts, func(w *Response, r *Request) {
			deadline, ok := r.Context().Deadline()
			want := timeout
			if want == 0 {
				want = 30 * time.Second
			}
			if left := time.Until(deadline); !ok || left > want || left < want-time.Second {
				t.Errorf("remaining time %s, expected %s", left, want)
			}
			Error(w, "Unavailable", 502)
		})
		if timeout < 0 {
			if err == nil {
				t.Fatal("accepted a negative timeout")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go srv.Serve(ln)
		defer srv.Close()
		c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(c, "GET / HTTP/1.1\r\nHost: studio.test\r\nConnection: close\r\n\r\n")
		raw, err := io.ReadAll(c)
		c.Close()
		if err != nil || !bytes.HasPrefix(raw, []byte("HTTP/1.1 502 Bad Gateway\r\n")) {
			t.Fatalf("%v: %q", err, raw)
		}
	}
}

func TestDrainBeforeResponseHeaders(t *testing.T) {
	for _, mode := range []string{"stream", "buffered"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			entered, release := make(chan struct{}, 1), make(chan struct{})
			s, err := New([]string{"site.test"}, 0, func(w *Response, r *Request) {
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				if mode == "stream" {
					_, _ = w.Stream(strings.NewReader("ok"), 2)
				} else {
					_, _ = w.Write([]byte("ok"))
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			stopped := make(chan error, 1)
			go func() { stopped <- s.Serve(ln) }()
			c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			end, _ := ctx.Deadline()
			if err := c.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: site.test\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			done := make(chan error, 1)
			go func() { done <- s.Shutdown(ctx) }()
			select {
			case err := <-stopped:
				if !errors.Is(err, net.ErrClosed) {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			close(release)
			b, err := io.ReadAll(c)
			if err != nil || !bytes.Contains(b, []byte("\r\nConnection: close\r\n")) || !bytes.HasSuffix(b, []byte("\r\n\r\nok")) {
				t.Fatalf("final response %q, err %v", b, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
