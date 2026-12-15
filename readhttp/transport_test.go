package readhttp

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Count application-level I/O on the real connection loop. A plain
// net.Conn deliberately exposes the two slices in a vectored response
// as separate writes. These counts do not represent kernel syscalls.
type transportConn struct {
	net.Conn
	request                               string
	reads, writes, joined, headers, bytes int
}

func (c *transportConn) RemoteAddr() net.Addr        { return &net.TCPAddr{} }
func (c *transportConn) Close() error                { return nil }
func (c *transportConn) SetDeadline(time.Time) error { return nil }
func (c *transportConn) Read(p []byte) (int, error) {
	if c.reads == 100 {
		return 0, io.EOF
	}
	c.reads++
	return copy(p, c.request), nil
}
func (c *transportConn) Write(p []byte) (int, error) {
	c.writes++
	if bytes.HasPrefix(p, []byte("HTTP/1.1 200 ")) {
		c.headers++
		_, body, ok := bytes.Cut(p, []byte("\r\n\r\n"))
		if !ok {
			return 0, io.ErrShortWrite
		}
		c.joined += len(body)
		c.bytes += len(body)
	} else {
		c.bytes += len(p)
	}
	return len(p), nil
}

func TestTransportShape(t *testing.T) {
	for _, tc := range []struct {
		method string
		size   int
	}{
		{"GET", 256}, {"GET", 8 << 10}, {"GET", 32 << 10}, {"GET", 60 << 10}, {"GET", 256 << 10}, {"HEAD", 1 << 20},
	} {
		c := &transportConn{request: tc.method + " / HTTP/1.1\r\nHost: test\r\n\r\n"}
		ctx, cancel := context.WithCancel(context.Background())
		payload := make([]byte, tc.size)
		s := &Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(payload) })}
		s.serveConn(ctx, &connection{Conn: c, cancel: cancel})
		want := tc.size
		if tc.method == "HEAD" {
			want = 0
		}
		writes, joined := 1, want
		if want > retainedLimit {
			writes, joined = 2, 0
		}
		if c.reads != 100 || c.headers != 100 || c.bytes != want*100 || c.writes != writes*100 || c.joined != joined*100 {
			t.Fatalf("unexpected I/O: %+v", c)
		}
		t.Logf("%s %d B: %d data reads, %d fallback writes, %d joined body bytes per response", tc.method, tc.size, c.reads/100, c.writes/100, c.joined/100)
	}
}

func TestHeadPrefixAndLimit(t *testing.T) {
	for _, typed := range []bool{false, true} {
		w := response{head: true, header: make(http.Header)}
		if typed {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		part := []byte("<ht")
		if n, err := w.Write(part); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
		part[0] = 'x'
		rest := "ml>" + strings.Repeat("a", bodyLimit-6)
		if n, err := io.WriteString(&w, rest); n != len(rest) || err != nil {
			t.Fatal(n, err)
		}
		if w.length != bodyLimit || typed && len(w.body) != 0 || !typed && (len(w.body) != sniffLimit || string(w.body[:6]) != "<html>") {
			t.Fatal("incorrect HEAD prefix or length")
		}
		c := new(bufferConn)
		if !w.send(c, false) {
			t.Fatal("HEAD failed")
		}
		media := "text/html; charset=utf-8"
		if typed {
			media = "application/octet-stream"
		}
		if !strings.Contains(c.String(), "Content-Type: "+media+"\r\n") || !strings.HasSuffix(c.String(), "Content-Length: 1048576\r\n\r\n") {
			t.Fatal(c.String())
		}
		w.reset()
		c.Reset()
		if _, err := w.WriteString("next"); err != nil || !w.send(c, false) || !strings.HasSuffix(c.String(), "Content-Length: 4\r\n\r\nnext") {
			t.Fatal("HEAD state carried over to GET")
		}
	}
	for _, head := range []bool{false, true} {
		w := response{head: head, header: make(http.Header)}
		w.Write([]byte("x"))
		if n, err := w.WriteString(strings.Repeat("y", bodyLimit)); n != 0 || err != http.ErrContentLength {
			t.Fatal(n, err)
		}
		c := new(bufferConn)
		if w.send(c, false) || !strings.HasPrefix(c.String(), "HTTP/1.1 500 ") {
			t.Fatal("oversized response stayed open")
		}
	}
}

func TestVectorBoundary(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	deadline := time.Now().Add(5 * time.Second)
	client.SetDeadline(deadline)
	server.SetDeadline(deadline)
	br := bufio.NewReader(client)
	w := response{header: make(http.Header)}
	for _, size := range []int{vectorThreshold, vectorThreshold - 1, vectorThreshold + 1, 1} {
		want := strings.Repeat("a", size-1) + "b"
		w.WriteString(want[:size-1])
		w.Write([]byte("b"))
		done := make(chan bool, 1)
		go func() { done <- w.send(server, false) }()
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !<-done || err != nil || string(got) != want {
			t.Fatalf("transfer %d: %v", size, err)
		}
		if joined := bytes.HasSuffix(w.wire.Bytes(), []byte(want)); joined != (size < vectorThreshold) {
			t.Fatalf("size %d joined=%t", size, joined)
		}
		for _, buf := range w.parts[:cap(w.parts)] {
			if buf != nil {
				t.Fatal("response storage retained")
			}
		}
		w.reset()
	}
}
