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
	if !w.send(c, false, false) || !bytes.HasSuffix(c.Bytes(), first) || s.bodies.count != 1 {
		t.Fatal("failed to retain the completed transfer")
	}
	w.reset()
	c.Reset()
	next := bytes.Repeat([]byte("y"), size-1)
	w.Write([]byte("z"))
	w.Write(next)
	if s.bodies.count != 0 || !w.send(c, false, false) || !bytes.HasSuffix(c.Bytes(), append([]byte("z"), next...)) {
		t.Fatal("buffer reuse changed the response")
	}
	if err := s.Shutdown(t.Context()); err != nil || s.bodies.bytes != 0 || s.bodies.bufs[0] != nil {
		t.Fatal("idle storage survived shutdown")
	}
}

type bufferConn struct {
	net.Conn
	bytes.Buffer
}

func (c *bufferConn) Write(p []byte) (int, error) { return c.Buffer.Write(p) }
func (c *bufferConn) Read(p []byte) (int, error)  { return c.Buffer.Read(p) }
