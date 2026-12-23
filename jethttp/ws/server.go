// Package ws serves text WebSockets on a dedicated JetHTTP listener behind
// a trusted TLS proxy. It does not enable upgrades on ordinary HTTP routes.
package ws

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" // Required by RFC 6455 section 4.2.2 for the handshake.
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
)

// Request is the read-only opening request. Do not modify it or retain it
// beyond the connection lifetime. Callbacks may run concurrently.
type Request = tcp.WebRequest

type Config struct {
	Host, Path, Origin string
	// Authorize returns a server-selected channel scoped to the tenant and
	// resource. Return "" to deny. It must be fast and safe for concurrent use.
	// A change of channel invalidates the session.
	Authorize func(*Request) string
	// Handle is optional for push-only endpoints. Authorize each action
	// separately. Return nil for no reply. Respect context cancellation.
	Handle func(context.Context, *Request, []byte) ([]byte, error)
	// HandleInline is mutually exclusive with Handle. Use for bounded synchronous
	// work only. Input is borrowed until return. A reply may alias the input.
	// Never retain it, pass it to another goroutine or access it after return.
	// The connection context is canceled if the callback exceeds five seconds.
	HandleInline    func(*Request, []byte) ([]byte, error)
	MaxConnections  int           // default 512
	MaxMessageBytes int           // default 64 KiB, maximum 1 MiB
	FramesPerSecond int           // default 64, including control and continuation frames
	QueueDepth      int           // default 8, maximum 64 pending frames per connection
	PingInterval    time.Duration // default 20 seconds, pong required within two intervals
	WriteTimeout    time.Duration // default 5 seconds
	// YieldUpTo opts into cooperative scheduling after text replies when
	// 2 through YieldUpTo sockets share this listener. Zero disables it.
	// Tune with the intended CPU quota, client count and latency budget.
	YieldUpTo int
	// AdaptiveScheduling samples active text replies and GOMAXPROCS to
	// decide when to yield. Experimental. Mutually exclusive with YieldUpTo.
	AdaptiveScheduling bool
}

type Server struct {
	cfg       Config
	listener  *tcp.Server
	mu        sync.RWMutex
	draining  bool
	topics    map[string]map[*peer]struct{}
	slow      atomic.Uint64
	peers     atomic.Int64
	scheduler *replyScheduler
}

// New validates the endpoint and its resource limits. Origin must be an
// exact serialized HTTPS origin. The path is literal and accepts no query.
func New(cfg Config) (*Server, error) {
	u, err := url.Parse(cfg.Origin)
	if err != nil || u.Scheme != "https" || !jethttp.ValidAuthority(u.Host) || cfg.Origin != "https://"+u.Host || !jethttp.LiteralPath(cfg.Path) || cfg.Authorize == nil {
		return nil, errors.New("ws: expected an HTTPS origin, literal path and authorizer")
	}
	if cfg.Handle != nil && cfg.HandleInline != nil {
		return nil, errors.New("ws: select a single message handler")
	}
	if cfg.MaxConnections < 0 || cfg.MaxMessageBytes < 0 || cfg.MaxMessageBytes > 1<<20 || cfg.QueueDepth < 0 || cfg.QueueDepth > 64 || cfg.FramesPerSecond < 0 || cfg.PingInterval < 0 || cfg.PingInterval > time.Hour || cfg.WriteTimeout < 0 {
		return nil, errors.New("ws: invalid limits")
	}
	if cfg.MaxConnections == 0 {
		cfg.MaxConnections = 512
	}
	if cfg.AdaptiveScheduling && cfg.YieldUpTo != 0 {
		return nil, errors.New("ws: select either AdaptiveScheduling or YieldUpTo")
	}
	if cfg.YieldUpTo < 0 || cfg.YieldUpTo == 1 || cfg.YieldUpTo > cfg.MaxConnections {
		return nil, errors.New("ws: YieldUpTo must be zero or between 2 and MaxConnections")
	}
	if cfg.MaxMessageBytes == 0 {
		cfg.MaxMessageBytes = 64 << 10
	}
	if cfg.FramesPerSecond == 0 {
		cfg.FramesPerSecond = 64
	}
	if cfg.QueueDepth == 0 {
		cfg.QueueDepth = 8
	}
	if cfg.PingInterval == 0 {
		cfg.PingInterval = 20 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 5 * time.Second
	}
	s := &Server{cfg: cfg, topics: make(map[string]map[*peer]struct{})}
	if cfg.AdaptiveScheduling {
		s.scheduler = &replyScheduler{start: time.Now()}
	}
	s.listener, err = tcp.NewWebsite(tcp.WebOptions{Hosts: []string{cfg.Host}, MaxConnections: cfg.MaxConnections, Socket: s.upgrade})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Serve takes ownership of ln. Serve returns net.ErrClosed on shutdown.
func (s *Server) Serve(ln net.Listener) error { return s.listener.Serve(ln) }

// Publish queues a UTF-8 event for current local subscribers. The count
// indicates queue admission, not delivery. A full queue disconnects only
// that subscriber. Callers may reuse data after Publish returns.
func (s *Server) Publish(channel string, data []byte) (int, error) {
	if channel == "" || len(data) > s.cfg.MaxMessageBytes || !utf8.Valid(data) {
		return 0, errors.New("ws: invalid channel or message")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.draining {
		return 0, net.ErrClosed
	}
	group := s.topics[channel]
	if len(group) == 0 {
		return 0, nil
	}
	var msg event
	if len(data) >= largeMessage {
		// Keep a page-sized payload in its original allocation class.
		msg = event{data: bytes.Clone(data), large: true}
	} else {
		// Server frames are unmasked and identical for every recipient.
		header := frameHeader(make([]byte, 0, len(data)+4), frame{textFrame, data})
		msg = event{data: append(header, data...)}
	}
	n := 0
	for p := range group {
		if p.enqueue(msg) {
			n++
		}
	}
	return n, nil
}

// SlowConsumers counts connections dropped because their queue filled.
func (s *Server) SlowConsumers() uint64 { return s.slow.Load() }

func (s *Server) drain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draining = true
	goingAway := closing(1001)
	for _, group := range s.topics {
		for p := range group {
			p.stop(goingAway)
		}
	}
}

// Shutdown stops admission and sends a going-away frame before disconnecting.
// A context deadline forces remaining sockets closed.
func (s *Server) Shutdown(ctx context.Context) error { s.drain(); return s.listener.Shutdown(ctx) }

// Close immediately closes all sockets.
func (s *Server) Close() error { s.drain(); return s.listener.Close() }

func (s *Server) upgrade(c net.Conn, r *Request) {
	key := r.Header.Get("Sec-WebSocket-Key")
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	if err != nil || len(raw) != 16 || r.Header.Get("Sec-WebSocket-Version") != "13" || r.URL.Path != s.cfg.Path || r.URL.RawQuery != "" {
		io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
		return
	}
	var channel string
	if r.Header.Get("Origin") == s.cfg.Origin {
		channel = s.cfg.Authorize(r)
	}
	if channel == "" {
		io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	p := &peer{
		server: s, req: r.WithContext(ctx), cancel: cancel, channel: channel,
		writer: bufio.NewWriterSize(c, 1024), out: make(chan event, s.cfg.QueueDepth), done: make(chan struct{}),
	}
	s.mu.Lock()
	if s.draining {
		s.mu.Unlock()
		return
	}
	group := s.topics[channel]
	if group == nil {
		group = make(map[*peer]struct{})
		s.topics[channel] = group
	}
	group[p] = struct{}{}
	s.peers.Add(1)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(group, p)
		s.peers.Add(-1)
		if len(group) == 0 {
			delete(s.topics, channel)
		}
		s.mu.Unlock()
	}()
	digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if _, err = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: "+base64.StdEncoding.EncodeToString(digest[:])+"\r\n\r\n"); err != nil {
		return
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer c.Close()
		defer cancel()
		defer func() { recover(); p.stop(frame{}) }()
		p.write(c)
	}()
	defer func() { p.stop(frame{}); <-finished }()
	p.read(c)
}
