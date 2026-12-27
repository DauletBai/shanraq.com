package tcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/jettest"
)

// A single stalled peer occupies the last connection slot, but must never
// monopolize the only action slot. Use virtual time and unbuffered pipes so
// a write cannot succeed just because it fits in a kernel send buffer.
func TestRepeatedPeerTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const limit = 100 * time.Millisecond
		const get = "GET /books HTTP/1.1\r\nHost: example.test\r\n\r\n"
		const partial = "POST /books HTTP/1.1\r\nHost: example.test\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{"
		var calls atomic.Int32
		action := func(context.Context, Input) Reply {
			calls.Add(1)
			return JSON(200, true)
		}
		s, err := NewBackend(Options{
			Host: "example.test", AllowAnonymous: true, MaxConnections: 2, MaxInFlight: 1,
			HeaderTimeout: limit, BodyTimeout: limit, WriteTimeout: limit,
		}, Resource{List: action, Create: action}.Routes("/books"))
		if err != nil {
			t.Fatal(err)
		}
		incoming := make(chan net.Conn)
		ln := scriptedListener{func() (net.Conn, error) {
			c, ok := <-incoming
			if !ok {
				return nil, net.ErrClosed
			}
			return c, nil
		}}
		stopped := make(chan error, 1)
		go func() { stopped <- s.Serve(ln) }()
		defer func() {
			s.Close()
			close(incoming) // Wake the scripted listener's Accept.
			if err := <-stopped; !errors.Is(err, net.ErrClosed) {
				t.Error(err)
			}
		}()
		connect := func() net.Conn {
			server, peer := net.Pipe()
			incoming <- server
			synctest.Wait()
			return peer
		}
		healthy := connect()
		defer healthy.Close()
		br := bufio.NewReader(healthy)
		for round := range 10 {
			for _, request := range []string{"GET /", partial, get} {
				peer := connect()
				if _, err := io.WriteString(peer, request); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				// Both connections must be accounted for at this point.
				extra := connect()
				if _, err := extra.Read(make([]byte, 1)); err != io.EOF {
					t.Fatalf("over capacity: %v", err)
				}
				extra.Close()
				if _, err := io.WriteString(healthy, get); err != nil {
					t.Fatal(err)
				}
				if r, body := jettest.Read(t, br, "GET", 200); r.Close || body != "true" {
					t.Fatal("healthy peer lost")
				}
				// Budget for an incomplete body followed by a blocked error reply.
				time.Sleep(limit)
				synctest.Wait()
				time.Sleep(limit)
				synctest.Wait()
				s.mu.Lock()
				active := len(s.active)
				s.mu.Unlock()
				if active != 1 {
					t.Fatalf("round %d: expected just the healthy peer, got %d", round, active)
				}
				if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
					t.Fatalf("round %d: stalled peer remained open: %v", round, err)
				}
				peer.Close()
			}
		}
		if calls.Load() != 40 {
			t.Fatalf("expected 30 healthy and 10 blocked replies, got %d", calls.Load())
		}
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}
