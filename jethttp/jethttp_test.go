package jethttp_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"shanraq.com/internal/jettest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

func ExampleNew() {
	books := jethttp.Resource{
		Get: func(ctx context.Context, in jethttp.Input) jethttp.Reply {
			if string(in.Param) != "42" {
				return jethttp.JSON(404, "missing")
			}
			return jethttp.JSON(200, "Go")
		},
	}
	server, err := jethttp.New(jethttp.Config{Host: "example.test", AllowAnonymous: true}, books.Routes("/books"))
	if err != nil {
		panic(err)
	}
	defer server.Close()
	fmt.Println("ready")
	// Output: ready
}

const host = "example.test"
const get = "GET /books/42 HTTP/1.1\r\nHost: example.test\r\n\r\n"

func start(t *testing.T, c jethttp.Config, h jethttp.Action, m ...jethttp.Middleware) (*jethttp.Server, string, <-chan error) {
	t.Helper()
	if c.Host == "" {
		c.Host = host
	}
	s, err := jethttp.New(c, jethttp.Resource{Get: h, Create: h}.Routes("/books"), m...)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	t.Cleanup(func() { s.Close() })
	return s, l.Addr().String(), done
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp4", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err = c.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, c net.Conn, data string) {
	t.Helper()
	if _, err := io.WriteString(c, data); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, br *bufio.Reader, method string, status int) (jettest.Response, string) {
	t.Helper()
	return jettest.Read(t, br, method, status)
}

func wait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
	}
	var zero T
	return zero
}

func TestConfiguration(t *testing.T) {
	ok := func(context.Context, string) (string, bool) { return "user", true }
	routes := jethttp.Resource{List: func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.JSON(200, true) }}.Routes("/")
	for _, c := range []jethttp.Config{
		{Host: host}, {Host: host, Authenticate: ok, AllowAnonymous: true},
		{Host: host, AllowAnonymous: true, MaxConnections: -1},
		{Host: host, AllowAnonymous: true, MaxConnections: 1, MaxInFlight: 2},
		{Host: host, AllowAnonymous: true, MaxRequests: -2},
		{Host: host, Authenticate: ok, HeaderTimeout: -1},
		{Host: "bad:65536", Authenticate: ok},
		{Host: "bad:0", Authenticate: ok},
		{Host: "bad:09", Authenticate: ok},
		{Host: "bad:", Authenticate: ok},
		{Host: "bad:1:80", Authenticate: ok},
		{Host: "a\r\nb", Authenticate: ok},
	} {
		if _, err := jethttp.New(c, routes); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestBearerAndAuthorization(t *testing.T) {
	var calls atomic.Int32
	config := jethttp.Config{Polling: true, Host: "example.test:8443", Authenticate: func(ctx context.Context, token string) (string, bool) {
		if jethttp.RequestID(ctx) == "" {
			t.Error("missing request id")
		}
		switch token {
		case "reader":
			return "reader", true
		case "editor/1==":
			return "editor", true
		case "empty":
			return "", true
		case "blank":
			return " \t", true
		case "panic":
			panic("private details")
		}
		return "anonymous", false
	}}
	onlyEditor := func(next jethttp.Action) jethttp.Action {
		return func(ctx context.Context, in jethttp.Input) jethttp.Reply {
			if in.Subject != "editor" {
				return jethttp.JSON(403, "denied")
			}
			return next(ctx, in)
		}
	}
	_, addr, _ := start(t, config, func(ctx context.Context, in jethttp.Input) jethttp.Reply {
		calls.Add(1)
		if in.ID != jethttp.RequestID(ctx) || in.Accept != "application/json" || in.UserAgent != "tester" || in.AcceptLanguage != "kk" || string(in.Path) != "/books/42" || in.Query.Get("text") != "Go & Rust" || strings.Join(in.Query["tag"], ",") != "a,b" {
			t.Errorf("bad input %+v", in)
		}
		return jethttp.JSON(200, in.Subject)
	}, onlyEditor)
	c := dial(t, addr)
	br := bufio.NewReader(c)
	for _, tc := range []struct {
		auth string
		code int
	}{
		{"", 401}, {"Basic x", 401}, {"Bearer invalid", 401}, {"Bearer bad token", 401}, {"Bearer empty", 401}, {"Bearer blank", 401}, {"Bearer panic", 500}, {"Bearer reader", 403}, {"bEaReR editor/1==", 200}, {"", 401},
	} {
		req := "GET /books/42?text=Go+%26+Rust&tag=a&tag=b HTTP/1.1\r\nhost: EXAMPLE.test:8443\r\nuser-agent: tester\r\nAccept: application/json\r\naccept-language: kk\r\n"
		if tc.auth != "" {
			req += "aUTHORIZATION: " + tc.auth + "\r\n"
		}
		write(t, c, req+"\r\n")
		r, body := read(t, br, "GET", tc.code)
		if (r.Header.Get("WWW-Authenticate") == "Bearer") != (tc.code == 401) || strings.Contains(body, "private") || strings.Contains(body, "editor/1") || tc.code == 200 && body != "\"editor\"" {
			t.Fatal(r.Header, body)
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestQueryAndFrames(t *testing.T) {
	var calls atomic.Int32
	_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true}, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		calls.Add(1)
		return jethttp.JSON(200, true)
	})
	for _, q := range []string{"%zz", "x=%ff", "x=%00", "a=1;b=2", "=b", "access%5Ftoken=x", strings.Repeat("k=1&", 32) + "k=1"} {
		c := dial(t, addr)
		write(t, c, strings.Replace(get, "42", "42?"+q, 1))
		read(t, bufio.NewReader(c), "GET", 400)
		c.Close()
	}
	for _, body := range []string{`{"a":1,"a":2}`, `"\uD800"`, `{}{}`} {
		c := dial(t, addr)
		write(t, c, fmt.Sprintf("POST /books HTTP/1.1\r\nHost: example.test\r\ncontent-type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body))
		read(t, bufio.NewReader(c), "POST", 400)
	}
	for _, extra := range []string{"host: example.test", "Connection: upgrade", "Authorization: Bearer x\r\nauthorization: Bearer y", "transfer-encoding: chunked", "X-Forwarded-For: proxy"} {
		c := dial(t, addr)
		write(t, c, get[:len(get)-2]+extra+"\r\n\r\n"+get)
		r, _ := read(t, bufio.NewReader(c), "GET", 400)
		if !r.Close {
			t.Error("kept invalid frame open")
		}
	}
	c := dial(t, addr)
	write(t, c, get[:len(get)-2]+"Authorization: Bearer x\r\n\r\n")
	read(t, bufio.NewReader(c), "GET", 400)
	if calls.Load() != 0 {
		t.Fatal("invalid request dispatched")
	}
}

func TestConnectionClose(t *testing.T) {
	for _, limit := range []int{0, 2} {
		var calls atomic.Int32
		_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true, MaxRequests: limit}, func(context.Context, jethttp.Input) jethttp.Reply {
			calls.Add(1)
			return jethttp.JSON(200, true)
		})
		c := dial(t, addr)
		head := strings.Replace(get, "GET", "HEAD", 1)
		if limit == 0 {
			head = head[:len(head)-2] + "connection: Close\r\n\r\n"
		}
		write(t, c, get[:len(get)-2]+"Connection: keep-alive\r\n\r\n"+head+get)
		br := bufio.NewReader(c)
		first, _ := read(t, br, "GET", 200)
		last, body := read(t, br, "HEAD", 200)
		if first.Close || !last.Close || body != "" || last.ContentLength != 4 {
			t.Fatal(first, last, body)
		}
		if _, err := br.ReadByte(); err != io.EOF || calls.Load() != 2 {
			t.Fatal(err, calls.Load())
		}
	}
}

func TestAdmissionAndDrain(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, addr, ended := start(t, jethttp.Config{MaxInFlight: 1, AllowAnonymous: true}, func(ctx context.Context, in jethttp.Input) jethttp.Reply {
		switch calls.Add(1) {
		case 1:
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		case 2:
		default:
			t.Error("unexpected action")
		}
		return jethttp.JSON(200, true)
	})
	first := dial(t, addr)
	write(t, first, get)
	wait(t, entered)
	overflow := dial(t, addr)
	write(t, overflow, get)
	r, b := read(t, bufio.NewReader(overflow), "GET", 503)
	if !r.Close || !strings.Contains(b, "busy") {
		t.Fatal(r, b)
	}
	close(release)
	read(t, bufio.NewReader(first), "GET", 200)
	write(t, first, get)
	read(t, bufio.NewReader(first), "GET", 200)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := wait(t, ended); !errors.Is(err, net.ErrClosed) {
		t.Error(err)
	}
	if _, err := first.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestShutdown(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprint("force=", force), func(t *testing.T) {
			var calls atomic.Int32
			entered, release, canceled := make(chan struct{}), make(chan struct{}), make(chan struct{})
			s, addr, ended := start(t, jethttp.Config{AllowAnonymous: true, Polling: true}, func(ctx context.Context, in jethttp.Input) jethttp.Reply {
				if calls.Add(1) != 1 {
					t.Error("second request entered")
					return jethttp.Reply{}
				}
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					close(canceled)
				}
				return jethttp.JSON(200, true)
			})
			first := dial(t, addr)
			write(t, first, get+get)
			wait(t, entered)
			idle := dial(t, addr)
			write(t, idle, "GET /")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.Shutdown(ctx) }()
			if !errors.Is(wait(t, ended), net.ErrClosed) {
				t.Fatal("listener still open")
			}
			if force {
				cancel()
				if !errors.Is(wait(t, done), context.Canceled) {
					t.Error("expected cancellation")
				}
				wait(t, canceled)
			} else {
				close(release)
				r, body := read(t, bufio.NewReader(first), "GET", 200)
				if !r.Close || body != "true" {
					t.Fatal(r, body)
				}
				if err := wait(t, done); err != nil {
					t.Error(err)
				}
			}
			if err := s.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
			if calls.Load() != 1 {
				t.Error(calls.Load())
			}
		})
	}
}

func TestSlowReads(t *testing.T) {
	config := jethttp.Config{AllowAnonymous: true, HeaderTimeout: 100 * time.Millisecond, BodyTimeout: 100 * time.Millisecond, IdleTimeout: 100 * time.Millisecond}
	_, addr, _ := start(t, config, func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.JSON(200, true) })
	for _, input := range []string{"GET /", get, get + "GET /", "POST /books HTTP/1.1\r\nHost: example.test\r\nContent-Type: application/json\r\nContent-Length: 7\r\n\r\n{"} {
		c := dial(t, addr)
		write(t, c, input)
		br := bufio.NewReader(c)
		if strings.HasPrefix(input, get) {
			read(t, br, "GET", 200)
		}
		if strings.HasPrefix(input, "POST") {
			read(t, br, "POST", 400)
		}
		if _, err := br.ReadByte(); err != io.EOF {
			t.Errorf("%q %v", input, err)
		}
	}
}

func TestConnectionLimit(t *testing.T) {
	_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true, MaxConnections: 1},
		func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.JSON(200, true) })
	first := dial(t, addr)
	br := bufio.NewReader(first)
	write(t, first, get)
	read(t, br, "GET", 200)
	// The idle keep-alive connection still occupies the only slot.
	second := dial(t, addr)
	if _, err := second.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected excess socket to close, got %v", err)
	}
	write(t, first, get)
	read(t, br, "GET", 200)
}

func TestVerifierDeadline(t *testing.T) {
	for _, polling := range []bool{false, true} {
		t.Run(fmt.Sprint("polling=", polling), func(t *testing.T) {
			c := jethttp.Config{Polling: polling, RequestTimeout: 50 * time.Millisecond}
			c.Authenticate = func(ctx context.Context, token string) (string, bool) {
				<-ctx.Done()
				if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
					t.Error(ctx.Err())
				}
				return "late", true
			}
			_, addr, _ := start(t, c, func(context.Context, jethttp.Input) jethttp.Reply {
				t.Error("dispatched after verifier deadline")
				return jethttp.JSON(200, true)
			})
			conn := dial(t, addr)
			write(t, conn, get[:len(get)-2]+"Authorization: Bearer test\r\n\r\n")
			r, _ := read(t, bufio.NewReader(conn), "GET", 503)
			if !r.Close {
				t.Error("kept timed-out connection open")
			}
		})
	}
}

func TestFailureReleasesAdmission(t *testing.T) {
	for _, polling := range []bool{false, true} {
		t.Run(fmt.Sprintf("polling=%t", polling), func(t *testing.T) {
			cfg := jethttp.Config{AllowAnonymous: true, MaxInFlight: 1, RequestTimeout: 100 * time.Millisecond, Polling: polling}
			var calls atomic.Int32
			_, addr, _ := start(t, cfg, func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
				switch calls.Add(1) {
				case 1:
					panic("private failure details")
				case 2:
					<-ctx.Done()
					// A late successful return must not escape as a 200.
				}
				return jethttp.JSON(200, true)
			})
			c := dial(t, addr)
			br := bufio.NewReader(c)
			write(t, c, get)
			if _, body := read(t, br, "GET", 500); body != `{"error":"internal_error"}` {
				t.Fatal(body)
			}
			write(t, c, get)
			if resp, body := read(t, br, "GET", 503); !resp.Close || body != `{"error":"unavailable"}` {
				t.Fatal(resp, body)
			}
			next := dial(t, addr)
			write(t, next, get)
			if _, body := read(t, bufio.NewReader(next), "GET", 200); body != "true" || calls.Load() != 3 {
				t.Fatal(body, calls.Load())
			}
		})
	}
}
