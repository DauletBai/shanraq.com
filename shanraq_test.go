package shanraq_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	shnrq "shanraq.com"
)

// Exercise the public API over one persistent socket. A standard HTTP
// client would mix its own connection pool and parser into this measurement.
func loopback(tb testing.TB) func([]byte, string) {
	tb.Helper()
	get := func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		if in.ID == "" || shnrq.RequestID(ctx) != in.ID || string(in.Param) != "42" {
			return shnrq.JSON(400, "invalid")
		}
		return shnrq.JSON(200, 42)
	}
	create := func(_ context.Context, in shnrq.Input) shnrq.Reply {
		if string(in.Body) != "42" {
			return shnrq.JSON(400, "invalid")
		}
		return shnrq.JSON(201, 42)
	}
	routes := shnrq.Resource{Get: get, Create: create}.Routes("/books")
	server, err := shnrq.New(shnrq.Config{Host: "loop.test", AllowAnonymous: true}, routes)
	if err != nil {
		tb.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { l.Close(); server.Close() })
	go server.Serve(l)
	c, err := net.DialTimeout("tcp4", l.Addr().String(), time.Second*3)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close() })
	if err = c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		tb.Fatal(err)
	}
	r := bufio.NewReader(c)
	var body [32]byte
	return func(request []byte, status string) {
		if _, err := c.Write(request); err != nil {
			tb.Fatal(err)
		}
		line, err := r.ReadSlice('\n')
		if err != nil || !bytes.HasPrefix(line, []byte(status)) {
			tb.Fatalf("status %q, error %v", line, err)
		}
		size := -1
		for {
			line, err = r.ReadSlice('\n')
			if err != nil {
				tb.Fatal(err)
			}
			if len(line) == 2 {
				break
			}
			if value, ok := bytes.CutPrefix(line, []byte("Content-Length: ")); ok {
				size, err = strconv.Atoi(string(bytes.TrimSpace(value)))
				if err != nil {
					tb.Fatal(err)
				}
			}
		}
		if size < 1 || size > len(body) {
			tb.Fatalf("length %d", size)
		}
		if _, err := io.ReadFull(r, body[:size]); err != nil || strings.TrimSpace(string(body[:size])) != "42" {
			tb.Fatalf("body %q, error %v", body[:size], err)
		}
	}
}

const readBook = "GET /books/42 HTTP/1.1\r\nHost: loop.test\r\n\r\n"

func TestJetHTTPKeepAlive(t *testing.T) {
	send := loopback(t)
	send([]byte(readBook), "HTTP/1.1 200 ")
	send([]byte("POST /books HTTP/1.1\r\nHost: loop.test\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n42"), "HTTP/1.1 201 ")
	send([]byte(readBook), "HTTP/1.1 200 ")
}
func BenchmarkJetHTTPKeepAlive(b *testing.B) {
	send := loopback(b)
	request := []byte(readBook)
	send(request, "HTTP/1.1 200 ")
	b.ReportAllocs()
	for b.Loop() {
		send(request, "HTTP/1.1 200 ")
	}
}
