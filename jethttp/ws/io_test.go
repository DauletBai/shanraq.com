package ws

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"
)

func TestReplySchedulingWindow(t *testing.T) {
	cfg := config()
	cfg.YieldUpTo = 513
	if _, err := New(cfg); err == nil {
		t.Fatal("accepted scheduling window above default connection limit")
	}
	cfg.MaxConnections = 3
	for _, n := range []int{-1, 1, 4} {
		cfg.YieldUpTo = n
		if _, err := New(cfg); err == nil {
			t.Fatalf("accepted YieldUpTo %d", n)
		}
	}
	cfg.YieldUpTo = 2
	cfg.HandleInline = inlineEcho
	s, dial := start(t, cfg)
	first, r := dial(request, "101")
	if s.shouldYield() {
		t.Fatal("single connection should not yield")
	}
	dial(request, "101")
	if !s.shouldYield() {
		t.Fatal("did not enter scheduling window")
	}
	third, last := dial(request, "101")
	if s.shouldYield() {
		t.Fatal("still yielding over limit")
	}
	if _, err := third.Write(masked(136, "\x03\xe8")); err != nil {
		t.Fatal(err)
	}
	expect(t, last, 8, "\x03\xe8")
	deadline := time.Now().Add(time.Second)
	for !s.shouldYield() {
		if time.Now().After(deadline) {
			t.Fatal("did not reenter scheduling window")
		}
		time.Sleep(time.Millisecond)
	}
	wire := append(masked(129, "one"), masked(129, "two")...)
	if _, err := first.Write(wire); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 1, "one")
	expect(t, r, 1, "two")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if s.peers.Load() != 0 {
		t.Fatal("session count leaked")
	}
}

func TestTCPFrameBoundaries(t *testing.T) {
	cfg := config()
	cfg.HandleInline = func(_ *Request, data []byte) ([]byte, error) {
		n, err := strconv.Atoi(string(data))
		return bytes.Repeat([]byte("z"), n), err
	}
	s, dial := start(t, cfg)
	c, r := dial(request, "101")
	for _, size := range []int{1020, 1021, 4095, 4096, 4097, 65535, 65536, 0, 1, 1024, 128} {
		if _, err := c.Write(masked(129, strconv.Itoa(size))); err != nil {
			t.Fatal(err)
		}
		f, err := readFrame(r)
		if err != nil || f.op != textFrame || !bytes.Equal(f.data, bytes.Repeat([]byte("z"), size)) {
			t.Fatalf("size %d: op %d, length %d, err %v", size, f.op, len(f.data), err)
		}
	}
	if n, err := s.Publish("demo=yes", bytes.Repeat([]byte("b"), 4096)); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	expect(t, r, textFrame, string(bytes.Repeat([]byte("b"), 4096)))
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.topics["demo=yes"]) != 1 {
		t.Fatal("expected an active subscriber")
	}
	for p := range s.topics["demo=yes"] {
		p.writeMu.Lock()
		retained := len(p.parts) != 2 || p.parts[0] != nil || p.parts[1] != nil
		p.writeMu.Unlock()
		if retained {
			t.Fatal("TCP write retained application data or lost its reusable vector")
		}
	}
}
