// Package readhttp provides an experimental, buffered HTTP/1.1 backend
// for trusted local reverse proxies. Mount only bounded GET/HEAD handlers.
// Use net/http.Server for public listeners, streams, upgrades and uploads.
package readhttp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	headerLimit    = 16 << 10
	maxConnections = 512
)

// Server accepts one loopback TCP listener. A connection runs a single
// handler at a time. Context cancellation follows handler return or Close,
// not a peer disconnect. Handlers must bound their own downstream work.
type Server struct {
	Handler http.Handler

	mu     sync.Mutex
	ln     net.Listener
	active map[net.Conn]context.CancelFunc
	closed bool
}

func (s *Server) Serve(ln net.Listener) error {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() || s.Handler == nil {
		return errors.New("readhttp: expected a loopback TCP listener and a handler")
	}
	s.mu.Lock()
	if s.closed || s.ln != nil {
		s.mu.Unlock()
		return http.ErrServerClosed
	}
	s.ln = ln
	s.active = make(map[net.Conn]context.CancelFunc)
	s.mu.Unlock()
	defer s.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return http.ErrServerClosed
			}
			return err
		}
		s.mu.Lock()
		if s.closed || len(s.active) >= maxConnections {
			s.mu.Unlock()
			conn.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.active[conn] = cancel
		s.mu.Unlock()
		go s.serveConn(ctx, conn, cancel)
	}
}

// Close stops admission, cancels request contexts and closes active sockets.
// It does not wait for application code to return.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln, active := s.ln, s.active
	s.active = nil
	s.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	for c, cancel := range active {
		cancel()
		c.Close()
	}
	return nil
}

func (s *Server) serveConn(ctx context.Context, c net.Conn, cancel context.CancelFunc) {
	defer func() {
		cancel()
		c.Close()
		s.mu.Lock()
		delete(s.active, c)
		s.mu.Unlock()
		if v := recover(); v != nil && v != http.ErrAbortHandler {
			slog.Error("readhttp: handler panic")
		}
	}()
	remote := c.RemoteAddr().String()
	limited := io.LimitedReader{R: c}
	reader := bufio.NewReader(&limited)
	w := response{header: make(http.Header)}
	var headers headerBlock
	var refreshed int64
	for ctx.Err() == nil {
		// Count bytes already read ahead for the next request against its limit.
		limited.N = headerLimit - int64(reader.Buffered())
		// Amortize deadline updates across busy keep-alive requests.
		now := time.Now()
		if now.Unix() != refreshed {
			if c.SetDeadline(now.Add(15*time.Second)) != nil {
				return
			}
			refreshed = now.Unix()
		}
		r, err := headers.read(reader)
		if err != nil {
			return
		}
		if !allowed(r) {
			io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
			return
		}
		headers.learn(r)
		r.RemoteAddr = remote
		head, closeAfter := r.Method == "HEAD", r.Close
		w.reset()
		requestCtx, done := context.WithCancel(ctx)
		// Both reader paths return a fresh, unshared request.
		*r = *r.WithContext(requestCtx)
		s.Handler.ServeHTTP(&w, r)
		done()
		if !w.send(c, head, closeAfter) {
			return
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
