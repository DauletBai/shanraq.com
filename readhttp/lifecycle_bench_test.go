package readhttp

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"shanraq.com/internal/respond"
)

// Drive the actual connection loop, including parsing, routing, response
// framing and cancellation, without an HTTP client or socket syscalls.
type replayConn struct {
	net.Conn
	left, replies int
	bad           bool
}

func (c *replayConn) RemoteAddr() net.Addr        { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *replayConn) SetDeadline(time.Time) error { return nil }
func (c *replayConn) Close() error                { return nil }

func (c *replayConn) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	c.left--
	if c.left%2 == 0 {
		return copy(p, "GET /items/42 HTTP/1.1\r\nHost: example.test\r\nUser-Agent: test\r\n\r\n"), nil
	}
	return copy(p, "GET /items/73 HTTP/1.1\r\nHost: example.test\r\nUser-Agent: test\r\n\r\n"), nil
}

func (c *replayConn) Write(p []byte) (int, error) {
	want := "\r\n\r\n" + `{"id":"42"}`
	if c.left%2 != 0 {
		want = "\r\n\r\n" + `{"id":"73"}`
	}
	if !bytes.HasPrefix(p, []byte("HTTP/1.1 200 OK\r\n")) || !bytes.HasSuffix(p, []byte(want)) {
		c.bad = true
	}
	c.replies++
	return len(p), nil
}

func replayHandler(observe func(context.Context)) http.Handler {
	type item struct {
		ID string `json:"id"`
	}
	mux := http.NewServeMux()
	mux.Handle("GET /items/{id}", respond.JSON(200, func(r *http.Request) (item, error) {
		if observe != nil {
			observe(r.Context())
		}
		return item{r.PathValue("id")}, nil
	}, nil))
	return mux
}

func replay(t testing.TB, h http.Handler, count int) {
	wire := &replayConn{left: count}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{Handler: h}
	s.serveConn(ctx, &connection{Conn: wire, cancel: cancel})
	if wire.bad || wire.replies != count {
		t.Fatalf("invalid replay: %d of %d responses", wire.replies, count)
	}
}

func BenchmarkRequestLifecycle(b *testing.B) {
	for _, tc := range []struct {
		name    string
		observe func(context.Context)
	}{
		{"JSON", nil},
		{"Err", func(c context.Context) {
			if c.Err() != nil {
				panic("early cancellation")
			}
		}},
		{"Done", func(c context.Context) {
			select {
			case <-c.Done():
				panic("early cancellation")
			default:
			}
		}},
		{"Child", func(c context.Context) { _, cancel := context.WithCancel(c); cancel() }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h := replayHandler(tc.observe)
			b.ReportAllocs()
			b.ResetTimer()
			replay(b, h, b.N)
		})
	}
}
