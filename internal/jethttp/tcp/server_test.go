package tcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/internal/jettest"

	"shanraq.com/internal/jethttp"
)

func TestFragmentedAndPipelined(t *testing.T) {
	var calls atomic.Int32
	s := &Server{NewHandler: func(context.Context) Handler {
		return func(req jethttp.Request) Reply {
			calls.Add(1)
			return Reply{Status: 200, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Body: req.Path}
		}
	}}
	c, peer := net.Pipe()
	defer peer.Close()
	done := make(chan struct{})
	go func() { s.serveConn(context.Background(), c, &connection{}); close(done) }()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	const line = " HTTP/1.1\r\nHost: example.test\r\n"
	const first = "GET /a" + line + "\r\n"
	const next = "HEAD /bb" + line + "User-Agent: two\r\n\r\n"
	const last = "GET /ccc" + line + "User-Agent: three\r\n\r\n"
	const bad = "GET /bad" + line + "Cookie: private\r\n\r\n"
	for _, part := range []string{first[:2], first[2 : len(first)-1], "\n" + next + last + bad + first} {
		if _, err := io.WriteString(peer, part); err != nil {
			t.Fatal(err)
		}
	}
	br := bufio.NewReader(peer)
	for _, tc := range []struct {
		method string
		status int
		body   string
		size   int64
	}{{"GET", 200, "/a", 2}, {"HEAD", 200, "", 3}, {"GET", 200, "/ccc", 4}, {"GET", 400, "", 0}} {
		r, data := jettest.Read(t, br, tc.method, tc.status)
		if int64(r.ContentLength) != tc.size || data != tc.body || r.Close != (tc.status == 400) {
			t.Fatal(r, data)
		}
	}
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
	<-done
}

func TestClose(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{NewHandler: func(context.Context) Handler {
		return func(req jethttp.Request) Reply {
			return Reply{Status: 200, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Body: req.Path}
		}
	}}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	defer s.Close()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, "GET /ok HTTP/1.1\r\nHost: example.test\r\n\r\n")
	jettest.Read(t, bufio.NewReader(c), "GET", 200)
	s.Close()
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestRejectInvalidReply(t *testing.T) {
	var e encoder
	for _, r := range []Reply{
		{Status: 200, ID: strings.Repeat("A", 24) + "\r\n"},
		{Status: 200, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Body: make([]byte, 65537)},
		{Status: 100, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"},
	} {
		if e.encodeAt(r, "", false, time.Now()) != nil {
			t.Fatal("invalid frame")
		}
	}
}

func TestCloseCancelsActiveHandler(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered, ended := make(chan struct{}), make(chan struct{})
	s := &Server{NewHandler: func(ctx context.Context) Handler {
		return func(jethttp.Request) Reply {
			close(entered)
			<-ctx.Done()
			close(ended)
			return Reply{}
		}
	}}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	defer s.Close()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: example.test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not run")
	}
	s.Close()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("handler context still active")
	}
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestBlockedWriteTimesOut(t *testing.T) {
	invoked := make(chan struct{})
	s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, WriteTimeout: 100 * time.Millisecond},
		Resource{List: func(context.Context, Input) Reply {
			close(invoked)
			return JSON(200, true)
		}}.Routes("/books"))
	if err != nil {
		t.Fatal(err)
	}
	c, peer := net.Pipe()
	defer peer.Close()
	done := make(chan struct{})
	go func() {
		s.serveConn(t.Context(), c, &connection{})
		close(done)
	}()
	// The other end never reads. A pipe has no send buffer.
	peer.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(peer, "GET /books HTTP/1.1\r\nHost: example.test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		select {
		case <-invoked:
		default:
			t.Fatal("did not reach the action")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write exceeded deadline")
	}
}

func TestRetryAfter(t *testing.T) {
	var e encoder
	for _, status := range []int{429, 503, 200} {
		for _, seconds := range []uint32{0, 3} {
			b := e.encodeAt(Reply{Status: status, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Body: []byte("42"), RetryAfterSeconds: seconds}, "", false, time.Now())
			if len(b) == 0 || strings.Contains(string(b), "\r\nRetry-After: 3\r\n") != (seconds == 3 && status != 200) {
				t.Fatal(string(b))
			}
		}
	}
}
