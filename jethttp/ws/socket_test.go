package ws

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const request = "GET /ws HTTP/1.1\r\nHost: app.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nOrigin: https://app.test\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nCookie: demo=yes\r\n\r\n"

func TestLoopback(t *testing.T) {
	var revoked atomic.Bool
	srv, connect := start(t, Config{Host: "app.test", Path: "/ws", Origin: "https://app.test",
		Authorize: func(r *Request) string {
			if !revoked.Load() && r.Header.Get("Cookie") == "demo=yes" {
				return "demo"
			}
			return ""
		},
		Handle: func(ctx context.Context, r *Request, b []byte) ([]byte, error) {
			if r.Header.Get("Cookie") != "demo=yes" || r.URL.Path != "/ws" {
				return nil, context.Canceled
			}
			return b, nil
		}})
	for _, tc := range []struct{ from, to, status string }{
		{"https://app.test", "https://other.test", "403"},
		{"demo=yes", "demo=no", "403"},
		{"GET /ws ", "GET /other ", "400"},
		{"GET /ws ", "GET /ws?token=x ", "400"},
		{"Host: app.test", "Host: other.test", "421"},
		{"Version: 13", "Version: 12", "400"},
		{"Connection: Upgrade", "Connection: close", "400"},
		{"Cookie:", "Content-Length: 0\r\nCookie:", "400"},
		{"Cookie:", "Origin: https://app.test\r\nCookie:", "400"},
	} {
		c, _ := connect(strings.Replace(request, tc.from, tc.to, 1), tc.status)
		c.Close()
	}
	c, r := connect(request, "101")
	check := func(op byte, text string, reply byte, want string) {
		t.Helper()
		if _, err := c.Write(masked(op, text)); err != nil {
			t.Fatal(err)
		}
		f, err := readFrame(r)
		if err != nil || f.op != reply || string(f.data) != want {
			t.Fatal(f, err)
		}
	}
	check(129, "Сәлем", 1, "Сәлем")
	check(137, "check", 10, "check")
	check(136, "\x03\xe8", 8, "\x03\xe8")
	c, r = connect(request, "101")
	revoked.Store(true)
	check(129, "expired", 8, "\x03\xf0")
	revoked.Store(false)
	c, r = connect(request, "101")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if f, err := readFrame(r); err != nil || f.op != closeFrame || string(f.data) != "\x03\xe9" {
		t.Fatal(f, err)
	}
	if _, err := r.ReadByte(); err == nil {
		t.Fatal("open after shutdown")
	}
}

func start(t *testing.T, cfg Config) (*Server, func(string, string) (net.Conn, *bufio.Reader)) {
	t.Helper()
	srv, err := New(cfg)

	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	t.Cleanup(func() { srv.Close() })
	go srv.Serve(ln)
	connect := func(wire, status string) (net.Conn, *bufio.Reader) {
		t.Helper()
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, wire); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(c)
		line, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "HTTP/1.1 "+status+" ") {
			t.Fatal(line, err)
		}
		var accept, version, date bool
		for {
			line, err = r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if line == "\r\n" {
				break
			}
			if line == "Sec-WebSocket-Version: 13\r\n" {
				version = true
			}
			if strings.HasPrefix(line, "Date: ") {
				date = true
			}
			if line == "Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n" {
				accept = true
			}
		}
		if strings.Contains(wire, "Sec-WebSocket-Version: 12\r\n") && !version {
			t.Error("missing supported WebSocket version")
		}
		if status != "101" && !date {
			t.Error("missing HTTP Date", status)
		}
		if accept != (status == "101") {
			t.Fatal("wrong handshake")
		}
		return c, r
	}
	return srv, connect
}
