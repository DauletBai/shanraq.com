package jethttp_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

// Exercise the request ID cursor, polling scopes and grouped reads across
// many buffer refills. Each HEAD must leave the next response untouched.
func TestPersistentPipeline(t *testing.T) {
	const count, group = 2048, 16
	var calls atomic.Int32
	_, addr, _ := start(t, jethttp.Config{
		AllowAnonymous: true, Polling: true, BatchReads: true, MaxRequests: count,
	}, func(ctx context.Context, in jethttp.Input) jethttp.Reply {
		calls.Add(1)
		return jethttp.JSON(200, in.ParamString())
	})
	c := dial(t, addr)
	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	seen := make(map[string]bool, count)
	for base := 0; base < count; base += group {
		var batch strings.Builder
		var methods [group]string
		for j := range group {
			methods[j] = "GET"
			if j%3 == 1 {
				methods[j] = "HEAD"
			}
			fmt.Fprintf(&batch, "%s /books/%d HTTP/1.1\r\nHost: example.test\r\n\r\n", methods[j], base+j)
		}
		write(t, c, batch.String())
		for j, method := range methods {
			i := base + j
			r, body := read(t, br, method, 200)
			id := r.Header.Get("X-Request-ID")
			expected := fmt.Sprintf("\"%d\"", i)
			if r.Close != (i == count-1) || len(id) != 26 || seen[id] || r.ContentLength != len(expected) {
				t.Fatalf("bad response %d: %v", i, r)
			}
			seen[id] = true
			if method == "HEAD" {
				expected = ""
			}
			if body != expected {
				t.Fatalf("response %d: %q", i, body)
			}
		}
	}
	if _, err := br.ReadByte(); err != io.EOF || calls.Load() != count {
		t.Fatalf("end=%v calls=%d", err, calls.Load())
	}
}

// Wait for the listener to stop accepting before releasing admitted work.
// No sleeps or assumptions about segmentation of the pipelined requests.
func TestConcurrentDrain(t *testing.T) {
	const clients = 16
	entered := make(chan struct{}, clients)
	release := make(chan struct{})
	var calls atomic.Int32
	s, addr, stopped := start(t, jethttp.Config{
		AllowAnonymous: true, Polling: true, BatchReads: true, MaxInFlight: clients,
	}, func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return jethttp.Reply{}
		}
		return jethttp.JSON(200, true)
	})
	connections := make([]net.Conn, clients)
	for i := range connections {
		connections[i] = dial(t, addr)
		write(t, connections[i], get+get)
	}
	for range clients {
		wait(t, entered)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- s.Shutdown(ctx) }()
	}
	if !errors.Is(wait(t, stopped), net.ErrClosed) {
		t.Fatal("listener did not close")
	}
	close(release)
	for _, c := range connections {
		br := bufio.NewReader(c)
		r, b := read(t, br, "GET", 200)
		if !r.Close || b != "true" {
			t.Fatal("lost final response", r, b)
		}
	}
	for range 2 {
		if err := wait(t, done); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != clients {
		t.Fatal("unexpected follow-up action", calls.Load())
	}
}
