package readhttp

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Simulate one fresh public connection. Drain the transferred prefix only
// after serveConn returns so premature reuse is visible to the receiver.
func replayHandoff(t testing.TB, s *Server, input string, want, dst []byte) {
	c := new(pipelineConn)
	c.src.Reset(input)
	ctx, cancel := context.WithCancel(context.Background())
	s.open = 1
	s.serveConn(ctx, &connection{Conn: c, cancel: cancel})
	if len(s.native.queue) != 1 || c.writes != 0 {
		t.Fatal("expected one handoff before dispatch")
	}
	next := <-s.native.queue
	if _, err := io.ReadFull(next, dst); err != nil || !bytes.Equal(dst, want) {
		t.Fatalf("incorrect handoff of %d bytes: %v", len(want), err)
	}
	if n, err := next.Read(dst); n != 0 || err != io.EOF {
		t.Fatalf("trailing bytes: %d, %v", n, err)
	}
	if err := next.Close(); err != nil || s.open != 0 {
		t.Fatalf("close: %v, open: %d", err, s.open)
	}
}

func handoffServer() *Server {
	h, mux := monitoredLookup()
	s := NewNative(&http.Server{Handler: h, ReadHeaderTimeout: 3 * time.Second}, mux)
	s.native.publicAddr = netip.MustParseAddrPort("127.0.0.1:8080")
	s.native.queue = make(chan net.Conn, 1)
	return s
}

func TestHandoffReaderOwnership(t *testing.T) {
	for _, n := range []int{1, handoffCopyLimit - 1, handoffCopyLimit, handoffCopyLimit + 1, publicReadAhead - 1} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			s := handoffServer()
			s.open = 1
			want := strings.Repeat("a", n)
			c := new(pipelineConn)
			c.src.Reset("!" + want)
			b := s.native.borrowBuffers(c)
			b.limited.N = headerLimit
			// Only the unread suffix counts, even after a native reply.
			r := b.stream.reader
			if _, err := r.ReadByte(); err != nil || r.Buffered() != n {
				t.Fatal("missing suffix", err)
			}
			if !s.transfer(&connection{Conn: c}, &b.stream) {
				t.Fatal("handoff failed")
			}
			next := <-s.native.queue
			defer next.Close()
			if reusable := b.scrub(new(response)); reusable != (n <= handoffCopyLimit) {
				t.Fatalf("unexpected reader reuse: %v", reusable)
			}
			got, err := io.ReadAll(next)
			if err != nil || string(got) != want {
				t.Fatalf("unread suffix changed after cleanup: %v", err)
			}
		})
	}
}

func TestFailedHandoffKeepsReader(t *testing.T) {
	s := handoffServer()
	s.native.queue = make(chan net.Conn) // No receiver during shutdown.
	s.native.Close()
	c := new(pipelineConn)
	c.src.Reset(strings.Repeat("x", handoffCopyLimit+1))
	b := s.native.borrowBuffers(c)
	b.limited.N = headerLimit
	if _, err := b.stream.reader.Peek(handoffCopyLimit + 1); err != nil {
		t.Fatal(err)
	}
	if s.transfer(&connection{Conn: c}, &b.stream) {
		t.Fatal("unexpected transfer to a closed listener")
	}
	if !b.scrub(new(response)) {
		t.Fatal("failed transfer should leave the reader available for cleanup")
	}
}

func TestPublicHandoffReadAhead(t *testing.T) {
	s := handoffServer()
	for _, wire := range []string{
		"G",
		"POST /api HTTP/1.1\r\nHost: example.test\r\nContent-Length: 3\r\n\r\na\x00b" + pipelineGET("42"),
		"GET /items/42 HTTP/1.1\r\nHost: example.test\r\nCookie: " + strings.Repeat("x", publicReadAhead) + "\r\n\r\n",
	} {
		replayHandoff(t, s, wire, []byte(wire), make([]byte, len(wire)))
	}
}

// Include probing and reading the prefix, exclude net/http parsing and TCP.
func BenchmarkPublicHandoff(b *testing.B) {
	const header = "POST /api HTTP/1.1\r\nHost: example.test\r\nX-Test: "
	for _, size := range []int{64, 256, 512, 1024, publicReadAhead} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			s := handoffServer()
			input := header + strings.Repeat("x", size-len(header)-4) + "\r\n\r\n"
			want, dst := []byte(input), make([]byte, size)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				replayHandoff(b, s, input, want, dst)
			}
		})
	}
}
