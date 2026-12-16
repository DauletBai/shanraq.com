package readhttp

import (
	"bytes"
	"net"
	"net/http"
	"testing"
)

func TestBodyCacheBounds(t *testing.T) {
	var cache bodyCache
	cache.put(bytes.Repeat([]byte("x"), bodyLimit))
	cache.put(bytes.Repeat([]byte("y"), 128<<10))
	if got := cache.take(100 << 10); len(got) != 0 || cap(got) != 128<<10 || !bytes.Equal(got[:cap(got)], make([]byte, cap(got))) {
		t.Fatal("expected an empty, cleared, best-fit buffer")
	}
	for range 20 {
		cache.put(make([]byte, bodyLimit))
	}
	if cache.bytes != idleBodyLimit || cache.count != idleBodyLimit/bodyLimit {
		t.Fatalf("byte cap: %d bytes, %d slots", cache.bytes, cache.count)
	}
	for cache.take(bodyLimit) != nil {
	}
	for range 20 {
		cache.put(make([]byte, 128<<10))
	}
	if cache.count != len(cache.bufs) || cache.take(bodyLimit) != nil {
		t.Fatal("incorrect slot cap or size match")
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.take(128<<10) != nil {
		t.Fatal("contended cache must miss")
	}
	cache.put(make([]byte, 128<<10))
}

func TestReuseAfterWriteAndDrain(t *testing.T) {
	s := new(Server)
	w := response{header: make(http.Header), cache: &s.bodies}
	const size = 256 << 10
	first := bytes.Repeat([]byte("x"), size)
	w.Write(first)
	c := new(bufferConn)
	if !w.send(c, false) || !bytes.HasSuffix(c.Bytes(), first) || s.bodies.count != 1 {
		t.Fatal("failed to retain the completed transfer")
	}
	w.reset()
	c.Reset()
	next := bytes.Repeat([]byte("y"), size-1)
	w.Write([]byte("z"))
	w.Write(next)
	if s.bodies.count != 0 || !w.send(c, false) || !bytes.HasSuffix(c.Bytes(), append([]byte("z"), next...)) {
		t.Fatal("buffer reuse changed the response")
	}
	if err := s.Shutdown(t.Context()); err != nil || s.bodies.bytes != 0 || s.bodies.bufs[0] != nil {
		t.Fatal("idle storage survived shutdown")
	}
}

func TestResponseStorageAfterBurst(t *testing.T) {
	w := response{header: make(http.Header)}
	c := new(bufferConn)
	send := func(size int) {
		t.Helper()
		body := bytes.Repeat([]byte("x"), size)
		c.Reset()
		if _, err := w.Write(body); err != nil || !w.send(c, false) {
			t.Fatal("response failed", err)
		}
		_, got, ok := bytes.Cut(c.Bytes(), []byte("\r\n\r\n"))
		if !ok || !bytes.Equal(got, body) {
			t.Fatal("wrong response after size change")
		}
		w.reset()
	}
	// A non-TCP writer joins the headers and body, growing both buffers.
	for range 2 {
		send(32 << 10)
		for range trimAfter - 1 {
			send(128)
		}
		if cap(w.body) < 32<<10 || w.wire.Cap() < 32<<10 {
			t.Fatal("storage discarded during alternating traffic")
		}
	}
	send(128)
	if cap(w.body) != 0 || w.wire.Cap() != 0 {
		t.Fatal("burst storage retained after sustained small responses")
	}
	send(128)
	send(32 << 10)
}

func TestTrimKeepsSmallBuffer(t *testing.T) {
	for _, largeBody := range []bool{false, true} {
		body, wire := 512, 32<<10
		if largeBody {
			body, wire = wire, body
		}
		w := response{body: make([]byte, 0, body), header: make(http.Header)}
		w.wire.Grow(wire)
		for range trimAfter {
			w.reset()
		}
		if largeBody && (cap(w.body) != 0 || w.wire.Cap() != 512) ||
			!largeBody && (cap(w.body) != 512 || w.wire.Cap() != 0) {
			t.Fatalf("body capacity %d, wire capacity %d", cap(w.body), w.wire.Cap())
		}
	}
}

type bufferConn struct {
	net.Conn
	bytes.Buffer
}

func (c *bufferConn) Write(p []byte) (int, error) { return c.Buffer.Write(p) }
func (c *bufferConn) Read(p []byte) (int, error)  { return c.Buffer.Read(p) }
