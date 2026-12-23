package ws

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A raised queue limit lets tests stage a whole burst before starting the writer.
func broadcastPeer(t testing.TB, dst io.Writer) *peer {
	t.Helper()
	cfg := config()
	cfg.QueueDepth = 16
	cfg.Authorize = func(*Request) string { return "demo" }
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{server: s, channel: "demo", req: &Request{}, out: make(chan event, cfg.QueueDepth),
		done: make(chan struct{}), writer: bufio.NewWriterSize(dst, 1024)}
	s.topics[p.channel] = map[*peer]struct{}{p: {}}
	return p
}

func TestBroadcastSharedFrame(t *testing.T) {
	p := broadcastPeer(t, io.Discard)
	q := &peer{out: make(chan event, 1), done: make(chan struct{})}
	p.server.topics[p.channel][q] = struct{}{}
	for _, size := range []int{0, 1, 125, 126, 4095, 4096, 65535, 65536} {
		data := bytes.Repeat([]byte("a"), size)
		if n, err := p.server.Publish(p.channel, data); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		clear(data)
		a, b := <-p.out, <-q.out
		first, second := a.data, b.data
		if size >= largeMessage {
			if !a.large || !b.large || &first[0] != &second[0] || string(first) != strings.Repeat("a", size) {
				t.Fatalf("invalid shared payload at %d", size)
			}
			continue
		}
		if len(first) < 2 || len(first) != len(second) || &first[0] != &second[0] || first[0] != 0x81 {
			t.Fatalf("expected one shared complete text frame for %d bytes", size)
		}
		r := bytes.NewReader(first)
		f, err := readFrame(r)
		if err != nil || r.Len() != 0 || string(f.data) != strings.Repeat("a", size) {
			t.Fatalf("corrupt event at %d bytes: %v", size, err)
		}
	}
}

type broadcastConn struct {
	net.Conn
	dst           io.Writer
	short, closed bool
}

func (c *broadcastConn) SetWriteDeadline(time.Time) error { return nil }
func (c *broadcastConn) Close() error                     { c.closed = true; return nil }
func (c *broadcastConn) Write(data []byte) (int, error) {
	if c.short {
		return len(data) - 1, nil
	}
	return c.dst.Write(data)
}

func TestBroadcastRevocation(t *testing.T) {
	var dst bytes.Buffer
	c := &broadcastConn{dst: &dst}
	p := broadcastPeer(t, c)
	checks := 0
	p.server.cfg.Authorize = func(*Request) string {
		checks++
		if checks >= 2 {
			return ""
		}
		return "demo"
	}
	for range 3 {
		if n, err := p.server.Publish(p.channel, []byte("private")); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	p.write(c)
	r := bufio.NewReader(&dst)
	expect(t, r, 8, "\x03\xf0")
	if checks != 2 || dst.Len()+r.Buffered() != 0 {
		t.Fatalf("authorization checks %d, extra bytes %d", checks, dst.Len()+r.Buffered())
	}
}

func TestBroadcastShortWrite(t *testing.T) {
	c := &broadcastConn{short: true}
	p := broadcastPeer(t, c)
	if p.broadcast(c, event{data: []byte{0x81, 0}}) || !c.closed {
		t.Fatal("short write left connection usable")
	}
}

func TestBroadcastBurst(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(client)
	p := broadcastPeer(t, c)
	for i := range 9 {
		if n, err := p.server.Publish(p.channel, bytes.Repeat([]byte{byte('a' + i)}, 128)); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	if !p.broadcast(c, <-p.out) || len(p.out) != 1 || len(p.parts) != 8 {
		t.Fatal("expected eight frames in one vector and one left in the queue")
	}
	for i := range 8 {
		expect(t, r, 1, strings.Repeat(string(rune('a'+i)), 128))
	}
	reply := strings.Repeat("r", 4096)
	if !p.send(c, frame{textFrame, []byte(reply)}) || !p.broadcast(c, <-p.out) {
		t.Fatal("failed to reuse connection after burst")
	}
	expect(t, r, 1, reply)
	expect(t, r, 1, strings.Repeat("i", 128))
	for _, slot := range p.parts[:cap(p.parts)] {
		if slot != nil {
			t.Fatal("writer retained a payload")
		}
	}
}

func BenchmarkBroadcast(b *testing.B) {
	c := &broadcastConn{dst: io.Discard}
	p := broadcastPeer(b, c)
	data := bytes.Repeat([]byte("x"), 128)
	for _, n := range []int{1, 8} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for range n {
					if admitted, err := p.server.Publish(p.channel, data); err != nil || admitted != 1 {
						b.Fatal(admitted, err)
					}
				}
				if !p.broadcast(c, <-p.out) {
					b.Fatal("write")
				}
			}
		})
	}
}

func TestBroadcastMixedSizes(t *testing.T) {
	var dst bytes.Buffer
	c := &broadcastConn{dst: &dst}
	p := broadcastPeer(t, c)
	messages := []string{"", "small", strings.Repeat("a", 4096), strings.Repeat("b", 65536), "end"}
	for _, msg := range messages {
		data := []byte(msg)
		if n, err := p.server.Publish(p.channel, data); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		clear(data)
	}
	for len(p.out) > 0 {
		if !p.broadcast(c, <-p.out) {
			t.Fatal("write failed")
		}
	}
	r := bufio.NewReader(&dst)
	for _, msg := range messages {
		expect(t, r, 1, msg)
	}
	if dst.Len()+r.Buffered() != 0 {
		t.Fatal("trailing data")
	}
}

func TestBroadcastBufferLimit(t *testing.T) {
	var dst bytes.Buffer
	c := &broadcastConn{dst: &dst}
	p := broadcastPeer(t, c)
	// Two 508-byte payloads plus their headers exactly fill the writer.
	msg := strings.Repeat("x", 508)
	for range 3 {
		if n, err := p.server.Publish(p.channel, []byte(msg)); n != 1 || err != nil {
			t.Fatal(n, err)
		}
	}
	if !p.broadcast(c, <-p.out) || len(p.out) != 1 || dst.Len() != 1024 {
		t.Fatalf("queued=%d, written=%d", len(p.out), dst.Len())
	}
	r := bufio.NewReader(&dst)
	expect(t, r, 1, msg)
	expect(t, r, 1, msg)
}
