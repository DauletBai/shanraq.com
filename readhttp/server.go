// Package readhttp provides Shanraq's buffered HTTP/1.1 server for reads.
// For native JSON reads and writes see [shanraq.com/jethttp].
// Listeners are loopback-only unless created by [NewPublic].
// Applications normally start it through [shanraq.com.Run].
//
// [NewMixed] builds a [Server] for marked GET and HEAD lookups. It uses
// [http.ReadRequest] for the first complete eligible header block and
// checks the winning route on every lookup. When a request falls outside
// the contract, the connection and unread bytes pass to [http.Server]
// before dispatch. The standard server owns that connection until close.
//
// A [Server] constructed directly serves only bounded reads. [NewNative]
// also admits unmarked typed lookups under the same bounded contract.
package readhttp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	headerLimit           = 16 << 10
	defaultMaxConnections = 512
	yieldPeersPerProc     = 3
)

// Server accepts one TCP listener. A connection runs a single
// handler at a time. Context cancellation follows handler return or Close,
// not a peer disconnect. Handlers must bound their own downstream work.
type Server struct {
	Handler http.Handler

	// MaxConnections limits open sockets, including idle keep-alives.
	// Zero uses 512. Excess connections are closed before parsing.
	MaxConnections int

	// NativeBatchWrites lets NewNative and NewMixed group up to eight
	// already buffered lookups per write. Enable only for fast, independent
	// handlers: later work can delay earlier replies. No waiting for a batch.
	NativeBatchWrites bool

	native    *fallback
	open      int // includes sockets transferred to the standard server
	bodies    bodyCache
	mu        sync.Mutex
	ln        net.Listener
	active    map[*connection]struct{}
	stopping  atomic.Bool
	drained   chan struct{}
	procs     int // scheduler width at startup, zero outside public Linux mode
	yieldRead atomic.Bool
}

type connection struct {
	net.Conn
	cancel   context.CancelFunc
	busy     atomic.Bool
	yield    bool      // owned by serveConn
	lastFast time.Time // written by serveConn under Server.mu
}

func (s *Server) Serve(ln net.Listener) (serveErr error) {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr == nil || s.Handler == nil {
		return errors.New("readhttp: expected a TCP listener and a handler")
	}
	if s.native != nil && s.native.publicAddr.IsValid() {
		want, got := s.native.publicAddr, addr.AddrPort()
		if !got.IsValid() || (want.Port() != 0 && want.Port() != got.Port()) ||
			(want.Addr().Unmap() != got.Addr().Unmap() && !(want.Addr().IsUnspecified() && got.Addr().IsUnspecified())) {
			return errors.New("readhttp: listener does not match HTTP_ADDR")
		}
		if s.NativeBatchWrites {
			return errors.New("readhttp: public listeners do not support batch writes")
		}
	} else if !addr.IP.IsLoopback() {
		return errors.New("readhttp: expected a loopback TCP listener and a handler")
	}
	limit := s.MaxConnections
	if limit < 0 {
		return errors.New("readhttp: negative connection limit")
	}
	if limit == 0 {
		limit = defaultMaxConnections
	}
	s.mu.Lock()
	if s.stopping.Load() {
		s.mu.Unlock()
		ln.Close()
		return http.ErrServerClosed
	}
	if s.ln != nil {
		s.mu.Unlock()
		return http.ErrServerClosed
	}
	s.ln = ln
	if runtime.GOOS == "linux" && s.native != nil && s.native.publicAddr.IsValid() {
		s.procs = runtime.GOMAXPROCS(0)
	}
	s.active = make(map[*connection]struct{})
	s.mu.Unlock()
	if f := s.native; f != nil {
		f.addr = addr
		done := make(chan error, 1)
		go func() {
			done <- f.server.Serve(f)
			// A stopped fallback must also unblock the outer accept loop.
			if !s.stopping.Load() {
				ln.Close()
			}
		}()
		defer func() {
			if err := <-done; !errors.Is(err, http.ErrServerClosed) {
				serveErr = err
			}
		}()
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.stopping.Load() {
				return http.ErrServerClosed
			}
			s.Close()
			if errors.Is(err, net.ErrClosed) {
				return http.ErrServerClosed
			}
			return err
		}
		s.mu.Lock()
		if s.stopping.Load() || s.open >= limit {
			s.mu.Unlock()
			conn.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		c := &connection{Conn: conn, cancel: cancel}
		s.active[c] = struct{}{}
		s.open++
		s.updateConnections()
		s.mu.Unlock()
		go s.serveConn(ctx, c)
	}
}

// Called with mu held. Few sockets per P do not justify extra CPU. With
// many ready peers the normal blocking read already schedules enough work.
func (s *Server) updateConnections() {
	n := len(s.active)
	s.bodies.setConnections(n)
	if s.procs > 1 {
		yield := n >= yieldPeersPerProc*s.procs && n < 16
		if s.yieldRead.Load() != yield {
			s.yieldRead.Store(yield)
		}
	}
}

// An open keep-alive can be idle. Sample fast exchanges at most once per
// millisecond per connection, only inside the small scheduling window.
// Count the last three sampling intervals so that a late sample does not
// immediately switch off hints for the other peers.
func (s *Server) activeForYield(c *connection, now time.Time) bool {
	const interval = time.Millisecond
	if now.Sub(c.lastFast) < interval {
		return c.yield
	}
	// Never wait behind admission or shutdown for an optional hint.
	if !s.mu.TryLock() {
		return false
	}
	defer s.mu.Unlock()
	c.lastFast = now
	c.yield = false
	if !s.yieldRead.Load() {
		return false
	}
	needed := yieldPeersPerProc * s.procs
	for peer := range s.active {
		if now.Sub(peer.lastFast) < 3*interval {
			needed--
			if needed == 0 {
				c.yield = true
				break
			}
		}
	}
	return c.yield
}

// Give other runnable connections a short turn before parking for input.
// Only do this on fast keep-alive exchanges, after the reply has gone out.
// A single yield may take longer than the budget under contention.
func (s *Server) yieldBeforeRead(c *connection, requestStart time.Time) {
	start := time.Now()
	if start.Sub(requestStart) >= 250*time.Microsecond || !s.activeForYield(c, start) {
		return
	}
	for range 32 {
		runtime.Gosched()
		if time.Since(start) >= 8*time.Microsecond {
			break
		}
	}
}

// Shutdown stops admission and closes idle or partially read connections.
// A running handler can finish writing its response. If ctx expires, call
// Close to cancel remaining work or Shutdown again to keep waiting.
func (s *Server) Shutdown(ctx context.Context) error {
	done := s.stop(false)
	if s.native != nil {
		if err := s.native.server.Shutdown(ctx); err != nil {
			return err
		}
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops admission, cancels request contexts and closes active sockets.
// It does not wait for application code to return.
func (s *Server) Close() error {
	s.stop(true)
	if s.native != nil {
		return s.native.server.Close()
	}
	return nil
}

func (s *Server) stop(force bool) <-chan struct{} {
	s.mu.Lock()
	var ln net.Listener
	if s.drained == nil {
		s.stopping.Store(true)
		ln = s.ln
		s.drained = make(chan struct{})
		if len(s.active) == 0 {
			s.finishDrain()
		}
	}
	done := s.drained
	var closing []*connection
	for c := range s.active {
		if force || !c.busy.Load() {
			closing = append(closing, c)
		}
	}
	s.mu.Unlock()

	if ln != nil {
		ln.Close()
	}
	for _, c := range closing {
		c.cancel()
		c.Close()
	}
	return done
}

// Called under s.mu once all connection workers have stopped using buffers.
func (s *Server) finishDrain() {
	clear(s.bodies.bufs[:])
	s.bodies.count, s.bodies.bytes = 0, 0
	close(s.drained)
}

func (s *Server) serveConn(ctx context.Context, c *connection) {
	transferred := false
	defer func() {
		c.cancel()
		if !transferred {
			c.Close()
		}
		s.mu.Lock()
		if _, tracked := s.active[c]; tracked && !transferred {
			s.open--
		}
		delete(s.active, c)
		s.updateConnections()
		if s.drained != nil && len(s.active) == 0 {
			s.finishDrain()
		}
		s.mu.Unlock()
		if v := recover(); v != nil && v != http.ErrAbortHandler {
			slog.Error("readhttp: handler panic")
		}
	}()
	buffers := s.native.borrowBuffers(c)
	stream := &buffers.stream
	stream.remote = c.RemoteAddr().String()
	stream.scopes = newRequestScopes(ctx)
	w := response{cache: &s.bodies, wire: *bytes.NewBuffer(buffers.frame)}
	buffers.frame = nil
	// Exact type only. Never unwrap middleware, including embedded muxes.
	if s.native == nil {
		stream.public, _ = s.Handler.(*PublicMux)
	} else {
		defer func() {
			if buffers.scrub(&w) {
				s.native.buffers.Put(buffers)
			}
		}()
	}
	handler := s.Handler
	firstProbe := s.native != nil && s.native.publicAddr.IsValid()
	if firstProbe {
		handler = s.native.server.Handler
	}
	var refreshed time.Time
	for !s.stopping.Load() {
		// Count bytes already read ahead for the next request against its limit.
		buffers.limited.N = headerLimit - int64(stream.reader.Buffered())
		// Refresh on elapsed time per connection. Avoid making all busy
		// sockets reset their timers on the same wall-clock second.
		var requestStart time.Time
		if firstProbe {
			if c.SetReadDeadline(time.Now().Add(s.native.server.ReadHeaderTimeout)) != nil {
				return
			}
		} else {
			if s.yieldRead.Load() {
				requestStart = time.Now()
			}
			if time.Since(refreshed) >= time.Second {
				refreshed = time.Now()
				if c.SetDeadline(refreshed.Add(15*time.Second)) != nil {
					return
				}
			}
		}
		m, size, err := stream.headers.peek(stream.reader)
		if err != nil {
			return
		}
		var route *publicRoute
		var value string
		if stream.public != nil && size != 0 {
			route, value = stream.public.match(m)
		}
		var r *http.Request
		if s.native != nil {
			r, size, err = s.native.lookup(stream, m, size)
			if err != nil {
				return
			}
			if r == nil {
				c.busy.Store(true)
				transferred = s.transfer(c, stream)
				return
			}
		} else if route == nil {
			r, err = stream.headers.consume(stream.reader, m, size)
			if err != nil {
				if err == errUnsupported && !s.stopping.Load() {
					io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
				}
				return
			}
		}
		if firstProbe {
			// The short header deadline must not consume the response budget.
			replyStart := time.Now()
			if c.SetDeadline(replyStart.Add(15*time.Second)) != nil {
				return
			}
			// Reuse this deadline for the next second of keep-alive traffic.
			refreshed = replyStart
		}
		// Publish busy before checking the stop flag. Shutdown either
		// sees an active writer or prevents dispatch, even on read-ahead.
		c.busy.Store(true)
		if s.stopping.Load() {
			return
		}
		closeAfter := false
		if route != nil {
			if !stream.dispatch(&w, route, value, m, size) {
				return
			}
		} else {
			closeAfter = r.Close
			stream.serveRequest(handler, &w, r, m, size)
		}
		batch := (route != nil && stream.public.BatchWrites) || (s.native != nil && s.NativeBatchWrites)
		if batch && stream.reader.Buffered() > 0 {
			if !stream.sendBatch(s, c.Conn, &w) {
				return
			}
		} else if !w.send(c.Conn, closeAfter || s.stopping.Load()) {
			return
		}
		// Release application header values before waiting for another request.
		w.reset()
		c.busy.Store(false)
		// Wait for evidence of connection reuse before spending CPU on
		// scheduling hints. A one-shot peer may already have closed.
		if firstProbe {
			firstProbe = false
		} else if !requestStart.IsZero() && stream.reader.Buffered() == 0 {
			s.yieldBeforeRead(c, requestStart)
		}
	}
}

func allowed(r *http.Request) bool {
	if r.Proto != "HTTP/1.1" || (r.Method != "GET" && r.Method != "HEAD") ||
		r.Host == "" || !strings.HasPrefix(r.RequestURI, "/") || r.Body != http.NoBody ||
		len(r.TransferEncoding) > 0 || r.Header["Expect"] != nil || r.Header["Upgrade"] != nil ||
		r.Header["Trailer"] != nil || len(r.Header) > 100 {
		return false
	}
	for i := 0; i < len(r.Host); i++ {
		b := r.Host[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte(".-_:[]", b) >= 0) {
			return false
		}
	}
	return true
}
