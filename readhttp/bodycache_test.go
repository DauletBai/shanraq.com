package readhttp

import (
	"bytes"
	"net"
	"net/http"
	"strconv"
	"strings"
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

func TestBodyCacheSizeChange(t *testing.T) {
	var cache bodyCache
	for range len(cache.bufs) {
		cache.put(make([]byte, 12<<10))
	}
	if cache.take(128<<10) != nil {
		t.Fatal("borrowed a short buffer")
	}
	cache.put(make([]byte, 128<<10))
	if b := cache.take(128 << 10); cap(b) != 128<<10 {
		t.Fatal("old workload blocked reuse")
	}
	for cache.take(12<<10) != nil {
	}
	cache.put(make([]byte, bodyLimit))
	if cache.take(16<<10) != nil || cache.bytes != bodyLimit {
		t.Fatal("borrowed an oversized buffer")
	}
}

func TestMediumPacketReuse(t *testing.T) {
	var cache bodyCache
	cache.setConnections(len(cache.bufs) + 1)
	w := response{header: make(http.Header), cache: &cache}
	for i, size := range []int{localBodyLimit, localBodyLimit + 1, 24 << 10, vectorThreshold - 1, vectorThreshold, 48 << 10, retainedLimit + 1, 24 << 10, 17} {
		c := new(bufferConn)
		want := bytes.Repeat([]byte{byte('a' + i)}, size)
		if i%2 == 0 {
			w.Header().Set("Content-Type", "text/plain")
		}
		if i == 1 {
			w.Header().Set("X-Extra", strings.Repeat("a", 600))
		}
		// Grow past the initial reservation, including across the vector boundary.
		cut := min(size, localBodyLimit+1)
		if _, err := w.Write(want[:cut]); err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteString(string(want[cut:])); err != nil {
			t.Fatal(err)
		}
		if size > localBodyLimit && size < vectorThreshold && w.prefix == nil {
			t.Fatal("missing header space")
		}
		if !w.send(c, false) {
			t.Fatalf("response %d failed", i)
		}
		fields, body, ok := bytes.Cut(c.Bytes(), []byte("\r\n\r\n"))
		if !ok || !bytes.Equal(body, want) || !bytes.HasPrefix(fields, []byte("HTTP/1.1 200 OK\r\n")) || !bytes.Contains(fields, []byte("Content-Length: "+strconv.Itoa(size))) || bytes.Contains(fields, []byte("X-Extra:")) != (i == 1) {
			t.Fatalf("incorrect framing or payload for %d bytes", size)
		}
		if cap(w.body) > localBodyLimit || w.prefix != nil {
			t.Fatalf("retained body after %d bytes", size)
		}
		for _, buf := range cache.bufs[:cache.count] {
			if !bytes.Equal(buf[:cap(buf)], make([]byte, cap(buf))) {
				t.Fatal("uncleared storage")
			}
		}
		w.reset()
	}
}

func TestMediumPacketShortWrite(t *testing.T) {
	var cache bodyCache
	cache.setConnections(len(cache.bufs) + 1)
	w := response{header: make(http.Header), cache: &cache}
	if _, err := w.WriteString(strings.Repeat("x", 24<<10)); err != nil {
		t.Fatal(err)
	}
	c := &interruptedConn{writes: 1}
	if w.send(c, false) || cache.count != 0 || w.prefix != nil || w.body != nil {
		t.Fatal("short write kept connection or storage")
	}
}

func TestMediumPacketGrowthAfterDisconnect(t *testing.T) {
	first := strings.Repeat("a", 12<<10)
	for _, size := range []int{24 << 10, 48 << 10} {
		second := strings.Repeat("b", size-len(first))
		var cache bodyCache
		cache.setConnections(len(cache.bufs) + 1)
		w := response{header: make(http.Header), cache: &cache}
		if _, err := w.WriteString(first); err != nil {
			t.Fatal(err)
		}
		cache.setConnections(len(cache.bufs))
		if _, err := w.WriteString(second); err != nil {
			t.Fatal(err)
		}
		c := new(bufferConn)
		if !w.send(c, false) {
			t.Fatal("send failed")
		}
		_, body, ok := bytes.Cut(c.Bytes(), []byte("\r\n\r\n"))
		if !ok || string(body) != first+second {
			t.Fatalf("corrupt %d-byte packet after disconnect", size)
		}
	}
}

func TestMediumPacketTransitions(t *testing.T) {
	var cache bodyCache
	w := response{header: make(http.Header), cache: &cache}
	data := bytes.Repeat([]byte("Z"), 24<<10)
	c := new(bufferConn)
	send := func(before, after int) {
		t.Helper()
		cache.setConnections(before)
		c.Reset()
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		cache.setConnections(after)
		if !w.send(c, false) || !bytes.HasSuffix(c.Bytes(), data) {
			t.Fatal("invalid transfer")
		}
		w.reset()
	}
	slots := len(cache.bufs)
	send(slots, slots)
	if cap(w.body) < len(data) || w.wire.Cap() < len(data) {
		t.Fatal("expected local storage")
	}
	send(slots, slots+1)
	if cap(w.body) != 0 || w.wire.Cap() != 0 {
		t.Fatal("local storage survived transition to shared buffers")
	}
	send(slots+1, slots)
	if cap(w.body) != 0 || w.prefix != nil || cache.count == 0 {
		t.Fatal("prefixed packet must return even when pressure subsides")
	}
	send(slots, slots)
	if cap(w.body) < len(data) {
		t.Fatal("did not resume local reuse")
	}
}
