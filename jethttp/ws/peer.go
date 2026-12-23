package ws

import (
	"bufio"
	"context"
	"net"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"
)

type peer struct {
	server  *Server
	req     *Request
	cancel  context.CancelFunc
	channel string
	out     chan event
	once    sync.Once
	done    chan struct{}
	final   frame
	writeMu sync.Mutex
	writer  *bufio.Writer
	parts   net.Buffers
}

func (p *peer) stop(f frame) {
	p.once.Do(func() { p.final = f; close(p.done) })
}

func (p *peer) enqueue(f event) bool {
	select {
	case <-p.done:
		return false
	default:
	}
	select {
	case p.out <- f:
		return true
	default:
		p.once.Do(func() {
			p.server.slow.Add(1)
			p.final = closing(1013)
			close(p.done)
		})
		return false
	}
}

func (p *peer) authorized() bool { return p.server.cfg.Authorize(p.req) == p.channel }

// Serialize each complete frame. Local replies use the reader goroutine
// directly. Only asynchronous broadcasts need the bounded queue.
func (p *peer) send(c net.Conn, f frame) bool {
	return p.sendObserved(c, f, nil)
}

// Sample the same monotonic clock as the write deadline, after acquiring
// the writer lock. A failed or skipped write never contributes a sample.
func (p *peer) sendObserved(c net.Conn, f frame, sample *time.Time) bool {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if f.op != closeFrame {
		select {
		case <-p.done:
			return true // leave the final close frame to write
		default:
		}
	}
	now := time.Now()
	if sample != nil {
		*sample = now
	}
	if c.SetWriteDeadline(now.Add(p.server.cfg.WriteTimeout)) != nil {
		return false
	}
	// Keep small replies on the buffered path. Just above the 1 KiB
	// buffer boundary, vector setup can cost more than the extra write.
	if len(f.data) >= largeMessage {
		if tcp, ok := c.(*net.TCPConn); ok {
			return p.writeLarge(tcp, f)
		}
	}
	if writeFrame(p.writer, f) != nil {
		// A direct broadcast must never follow a partial buffered frame.
		c.Close()
		return false
	}
	return true
}

// Called with writeMu held. The header borrows the empty writer buffer.
func (p *peer) writeLarge(c *net.TCPConn, f frame) bool {
	if p.writer.Flush() != nil {
		return false
	}
	header := frameHeader(p.writer.AvailableBuffer(), f)
	return p.writeParts(c, [][]byte{header, f.data}, len(header)+len(f.data))
}

// Reuse the vector for replies and bursts. WriteTo consumes its slice
// headers even on partial writes, so always restore and clear the slots.
func (p *peer) writeParts(c *net.TCPConn, parts [][]byte, size int) bool {
	if cap(p.parts) < len(parts) {
		p.parts = make(net.Buffers, len(parts))
	}
	p.parts = p.parts[:len(parts)]
	slots := p.parts
	copy(slots, parts)
	n, err := p.parts.WriteTo(c)
	clear(slots)
	p.parts = slots
	if err != nil || n != int64(size) {
		// No further frames may follow an incomplete write.
		c.Close()
		return false
	}
	return true
}

func (p *peer) write(c net.Conn) {
	cfg := &p.server.cfg
	tick := time.NewTicker(cfg.PingInterval)
	defer tick.Stop()
	for {
		var msg event
		select {
		case <-p.done:
			if p.final.op == closeFrame {
				p.send(c, p.final)
			}
			return
		case <-tick.C:
		case msg = <-p.out:
		}
		select {
		case <-p.done:
			continue
		default:
		}
		if !p.authorized() {
			p.stop(closing(1008))
			continue
		}
		if msg.data == nil {
			if !p.send(c, frame{op: pingFrame}) {
				return
			}
		} else if !p.broadcast(c, msg) {
			return
		}
	}
}

const handlerTimeout = 5 * time.Second

// A successful Stop guarantees that this callback cannot run in the next
// message. If Stop loses the race the session is terminal. Never reset a
// timer that may still be canceling a request.
type watchdog struct{ timer *time.Timer }

func (w *watchdog) start(timeout time.Duration, cancel context.CancelFunc) {
	if w.timer == nil {
		w.timer = time.AfterFunc(timeout, cancel)
	} else {
		w.timer.Reset(timeout)
	}
}

func (w *watchdog) stop() {
	if w.timer != nil {
		w.timer.Stop()
	}
}

func (p *peer) handle(data []byte, guard *watchdog) ([]byte, bool) {
	cfg := &p.server.cfg
	if cfg.HandleInline != nil {
		start := time.Now()
		guard.start(handlerTimeout, p.cancel)
		reply, err := cfg.HandleInline(p.req, data)
		stopped := guard.timer.Stop()
		return reply, stopped && err == nil && time.Since(start) < handlerTimeout && p.req.Context().Err() == nil
	}
	ctx, cancel := context.WithTimeout(p.req.Context(), handlerTimeout)
	defer cancel()
	reply, err := cfg.Handle(ctx, p.req, data)
	return reply, err == nil && ctx.Err() == nil
}

func (s *Server) shouldYield() bool {
	if s.cfg.YieldUpTo == 0 {
		return false
	}
	n := s.peers.Load()
	return n > 1 && n <= int64(s.cfg.YieldUpTo)
}

func (p *peer) read(c net.Conn) {
	cfg := &p.server.cfg
	var guard watchdog
	var lastWindow int64
	defer guard.stop()
	reader := bufio.NewReaderSize(c, 1024)
	d := decoder{borrow: cfg.HandleInline != nil, reader: reader, limit: cfg.MaxMessageBytes, maxFrames: cfg.FramesPerSecond}
	renew := func() error { return c.SetReadDeadline(time.Now().Add(2 * cfg.PingInterval)) }
	if renew() != nil {
		return
	}
	for {
		f, err := d.next()
		if err != nil {
			return
		}
		select {
		case <-p.done:
			return
		default:
		}
		switch f.op {
		case closeFrame:
			p.stop(f)
			return
		case pingFrame:
			f.op = pongFrame
		case pongFrame:
			if renew() != nil {
				return
			}
			continue
		case textFrame:
			if (cfg.Handle == nil && cfg.HandleInline == nil) || !p.authorized() {
				p.stop(closing(1008))
				return
			}
			reply, ok := p.handle(f.data, &guard)
			if !ok || len(reply) > d.limit || !utf8.Valid(reply) {
				p.stop(closing(1011))
				return
			}
			if reply == nil {
				continue
			}
			if !p.authorized() {
				p.stop(closing(1008))
				return
			}
			f.data = reply
		}
		// Borrowed bytes belong to this frame. Drain any next-frame
		// bytes without yielding, as well as control traffic.
		eligible := f.op == textFrame && reader.Buffered() == d.pending
		if scheduler := p.server.scheduler; scheduler != nil && eligible {
			var sample time.Time
			if !p.sendObserved(c, f, &sample) {
				return
			}
			if !sample.IsZero() && scheduler.shouldYield(&lastWindow, sample) {
				runtime.Gosched()
			}
			continue
		}
		if !p.send(c, f) {
			return
		}
		if eligible && p.server.shouldYield() {
			runtime.Gosched()
		}
	}
}
