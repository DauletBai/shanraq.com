package ws

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func config() Config {
	return Config{Host: "app.test", Path: "/ws", Origin: "https://app.test",
		Authorize: func(r *Request) string { return r.Header.Get("Cookie") }}
}

func expect(t *testing.T, r *bufio.Reader, op byte, data string) {
	t.Helper()
	f, err := readFrame(r)
	if err != nil || f.op != op || string(f.data) != data {
		t.Fatalf("got %d %q %v, expected %d %q", f.op, f.data, err, op, data)
	}
}

func TestChannelIsolation(t *testing.T) {
	cfg := config()
	var revoked atomic.Bool
	cfg.Authorize = func(r *Request) string {
		if r.Header.Get("Cookie") == "demo=yes" && revoked.Load() {
			return "different"
		}
		return r.Header.Get("Cookie")
	}
	s, dial := start(t, cfg)
	_, a := dial(request, "101")
	_, b := dial(strings.Replace(request, "demo=yes", "demo=no", 1), "101")
	c, d := dial(strings.Replace(request, "Connection: Upgrade", "Connection: Upgrade,keep-alive", 1), "101")
	data := []byte("published")
	if n, e := s.Publish("demo=yes", data); n != 2 || e != nil {
		t.Fatal(n, e)
	}
	clear(data)
	if n, e := s.Publish("demo=no", []byte("private")); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	expect(t, a, 1, "published")
	expect(t, d, 1, "published")
	expect(t, b, 1, "private")
	if _, e := c.Write(masked(129, "unexpected")); e != nil {
		t.Fatal(e)
	}
	expect(t, d, 8, "\x03\xf0")
	revoked.Store(true)
	if _, e := s.Publish("demo=yes", []byte("secret")); e != nil {
		t.Fatal(e)
	}
	expect(t, a, 8, "\x03\xf0")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, b, 8, "\x03\xe9")
	if _, err := s.Publish("demo=no", data); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestBoundedFanout(t *testing.T) {
	cfg := config()
	cfg.QueueDepth = 1
	cfg.WriteTimeout = 250 * time.Millisecond
	s, dial := start(t, cfg)
	_, healthy := dial(request, "101")
	// A pipe without a reader makes the first write block deterministically.
	server, client := net.Pipe()
	defer client.Close()
	defer server.Close()
	p := &peer{req: &Request{}, server: s, channel: "demo=yes", out: make(chan event, 1), done: make(chan struct{}), writer: bufio.NewWriter(server)}
	p.req.Header = make(map[string][]string)
	p.req.Header.Set("Cookie", "demo=yes")
	s.mu.Lock()
	s.topics[p.channel][p] = struct{}{}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { defer close(done); p.write(server) }()
	for i := range 4 {
		if _, err := s.Publish("demo=yes", []byte("event")); err != nil {
			t.Fatal(err)
		}
		expect(t, healthy, 1, "event")
		if i == 0 {
			// net.Pipe has consumed the first header byte only.
			if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Read(make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := s.SlowConsumers(); n != 1 {
		t.Fatalf("dropped %d", n)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("writer failed to exit")
	}
	if string(p.final.data) != "\x03\xf5" {
		t.Fatal(p.final)
	}
}

func TestHeartbeat(t *testing.T) {
	cfg := config()
	cfg.PingInterval = 100 * time.Millisecond
	_, dial := start(t, cfg)
	c, r := dial(request, "101")
	for range 3 {
		expect(t, r, 9, "")
		if _, err := c.Write(masked(138, "")); err != nil {
			t.Fatal(err)
		}
	}
	// Stop answering. Neither server pings nor unrelated frames can keep a
	// connection alive forever without pongs.
	if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := readFrame(r); err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				t.Fatal("peer not evicted")
			}
			return
		}
	}
}

func TestConcurrentPublishAndReply(t *testing.T) {
	cfg := config()
	cfg.QueueDepth = 64
	cfg.Handle = func(ctx context.Context, r *Request, b []byte) ([]byte, error) { return b, nil }
	s, dial := start(t, cfg)
	c, r := dial(request, "101")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10 {
				if n, e := s.Publish("demo=yes", []byte("push")); n != 1 || e != nil {
					t.Error(n, e)
				}
			}
		})
	}
	for range 10 {
		if _, err := c.Write(masked(129, "reply")); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]int{}
	for range 50 {
		f, err := readFrame(r)
		if err != nil || f.op != 1 {
			t.Fatal(f, err)
		}
		got[string(f.data)]++
	}
	wg.Wait()
	if got["reply"] != 10 || got["push"] != 40 {
		t.Fatal(got)
	}
}

func TestLimits(t *testing.T) {
	for _, set := range []func(*Config){
		func(c *Config) { c.Origin = "http://app.test" },
		func(c *Config) { c.Origin = "https://app.test/x" },
		func(c *Config) { c.Authorize = nil },
		func(c *Config) { c.Host = "*" },
		func(c *Config) { c.Path = "bad" },
		func(c *Config) { c.QueueDepth = 65 },
		func(c *Config) { c.PingInterval = -1 },
		func(c *Config) { c.MaxConnections = -1 },
		func(c *Config) { c.MaxMessageBytes = 1<<20 + 1 },
	} {
		cfg := config()
		set(&cfg)
		if _, err := New(cfg); err == nil {
			t.Fatalf("accepted %+v", cfg)
		}
	}
	cfg := config()
	cfg.MaxMessageBytes = 4
	s, dial := start(t, cfg)
	for _, msg := range []string{"invalid", "\xff"} {
		if _, e := s.Publish("demo", []byte(msg)); e == nil {
			t.Fatal(msg)
		}
	}
	c, r := dial(request, "101")
	if _, e := c.Write(masked(129, "large")); e != nil {
		t.Fatal(e)
	}
	expect(t, r, 8, "\x03\xf1")
}

func TestShutdownCancelsHandler(t *testing.T) {
	t.Run("owned", func(t *testing.T) { checkShutdownCancelsHandler(t, false) })
	t.Run("inline", func(t *testing.T) { checkShutdownCancelsHandler(t, true) })
}

func checkShutdownCancelsHandler(t *testing.T, inline bool) {
	started := make(chan struct{})
	cfg := config()
	wait := func(ctx context.Context) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if inline {
		cfg.HandleInline = func(r *Request, _ []byte) ([]byte, error) { return wait(r.Context()) }
	} else {
		cfg.Handle = func(ctx context.Context, _ *Request, _ []byte) ([]byte, error) { return wait(ctx) }
	}
	s, dial := start(t, cfg)
	c, r := dial(request, "101")
	if _, err := c.Write(masked(129, "run")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, r, 8, "\x03\xe9")
}
