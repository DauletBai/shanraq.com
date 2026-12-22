package tcp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"runtime"
	"testing"
	"time"
)

// replayConn isolates the server's work from the network and load generator.
// One read delivers one request. A short or failed response aborts the run.
type replayConn struct {
	net.Conn
	pb       *testing.PB
	b        *testing.B
	complete bool
	wire     []byte
	status   []byte
	want     []byte
}

func (c *replayConn) Read(p []byte) (int, error) {
	if !c.pb.Next() {
		c.complete = true
		return 0, io.EOF
	}
	return copy(p, c.wire), nil
}
func (c *replayConn) Write(p []byte) (int, error) {
	if !bytes.HasPrefix(p, c.status) || !bytes.HasSuffix(p, c.want) {
		c.b.Errorf("unexpected response %q", p)
		return 0, io.ErrUnexpectedEOF
	}
	return len(p), nil
}
func (*replayConn) Close() error                     { return nil }
func (*replayConn) SetDeadline(time.Time) error      { return nil }
func (*replayConn) SetReadDeadline(time.Time) error  { return nil }
func (*replayConn) SetWriteDeadline(time.Time) error { return nil }

// BenchmarkBackend measures one complete server turn without kernel I/O.
// Use -cpu=2 for 128 simulated connections.
func BenchmarkBackend(b *testing.B) {
	type book struct{ Title string }
	const body = `{"Title":"Go"}`
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		b.Run(method, func(b *testing.B) {
			wire := method + " /books/42 HTTP/1.1\r\nHost: example.test\r\n"
			if method == "PUT" {
				wire += fmt.Sprintf("Content-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
			} else {
				wire += "\r\n"
			}
			status, suffix := "HTTP/1.1 200 ", body
			if method == "DELETE" {
				status, suffix = "HTTP/1.1 204 ", "\r\n\r\n"
			}
			handle := func(ctx context.Context, in Input) Reply {
				if ctx.Err() != nil || RequestID(ctx) != in.ID || string(in.Param) != "42" || in.Method != method {
					b.Error("invalid action input")
				}
				// Isolate the no-body turn from application DTOs and JSON work.
				if method == "DELETE" {
					return Reply{Status: 204}
				}
				v := book{"Go"}
				if method == "PUT" && in.Decode(&v) != nil {
					b.Error("invalid JSON input")
				}
				return JSON(200, v)
			}
			s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, Polling: true}, Resource{Get: handle, Replace: handle, Delete: handle}.Routes("/books"))
			if err != nil {
				b.Fatal(err)
			}
			b.SetParallelism(max(1, 128/runtime.GOMAXPROCS(0)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c := &replayConn{b: b, pb: pb, wire: []byte(wire), status: []byte(status), want: []byte(suffix)}
				s.serveConn(ctx, c, &connection{})
				if !c.complete {
					b.Error("incomplete replay")
				}
			})
		})
	}
}

// BenchmarkJSONReply compares the cost of returning a decoded record by
// value or by address. Both variants own the output and check its bytes.
func BenchmarkJSONReply(b *testing.B) {
	type item struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Stock int    `json:"stock"`
	}
	const data = `{"id":42,"name":"book","stock":5}`
	in := Input{Body: []byte(data)}
	for _, variant := range []string{"Value", "Pointer"} {
		b.Run(variant, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var record item
				if err := in.Decode(&record); err != nil {
					b.Fatal(err)
				}
				var reply Reply
				if variant == "Pointer" {
					reply = JSON(200, &record)
				} else {
					reply = JSON(200, record)
				}
				if reply.Status != 200 || string(reply.Body) != data {
					b.Fatal("incorrect reply")
				}
			}
		})
	}
}
