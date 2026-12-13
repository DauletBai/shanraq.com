// Package realtime broadcasts JSON events to SSE and WebSocket subscribers.
// Each hub lives in one process. Create channels at application startup.
package realtime

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrClosed   = errors.New("realtime: hub closed")
	ErrFull     = errors.New("realtime: connection limit reached")
	ErrTooLarge = errors.New("realtime: message too large")
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

// Options sets bounds for one hub. Zero values select defaults.
type Options struct {
	Origin          string        // Exact public origin behind a TLS proxy, otherwise derived from the request
	FramesPerSecond int           // 128 inbound WebSocket frames per connection
	MaxConnections  int           // 1024 across all channels
	Queue           int           // 32 pending messages per connection
	History         int           // 64 messages per channel
	MaxBytes        int           // 16 KiB per JSON payload
	Heartbeat       time.Duration // 15 seconds
	WriteTimeout    time.Duration // 5 seconds
}

type Hub struct {
	opts     Options
	mu       sync.Mutex
	closed   bool
	drained  chan struct{}
	channels map[string]*Channel
	stats    Stats
}

// Stats is a snapshot of the hub's counters.
type Stats struct {
	Active                    int
	Published, Slow, Rejected uint64
}

func (h *Hub) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stats
}

// New ties all subscriptions, including upgraded connections, to ctx.
func New(ctx context.Context, opts Options) *Hub {
	if opts.Origin != "" {
		u, err := url.Parse(opts.Origin)
		if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || opts.Origin != u.Scheme+"://"+u.Host {
			panic("realtime: invalid public origin")
		}
	}
	if opts.FramesPerSecond == 0 {
		opts.FramesPerSecond = 128
	}
	if opts.MaxConnections == 0 {
		opts.MaxConnections = 1024
	}
	if opts.Queue == 0 {
		opts.Queue = 32
	}
	if opts.History == 0 {
		opts.History = 64
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = 16 << 10
	}
	if opts.Heartbeat == 0 {
		opts.Heartbeat = 15 * time.Second
	}
	if opts.WriteTimeout == 0 {
		opts.WriteTimeout = 5 * time.Second
	}
	if opts.FramesPerSecond < 1 || opts.MaxConnections < 1 || opts.Queue < 1 || opts.History < 1 || opts.MaxBytes < 1 || opts.Heartbeat <= 0 || opts.WriteTimeout <= 0 {
		panic("realtime: options must be positive")
	}
	h := &Hub{opts: opts, drained: make(chan struct{}), channels: make(map[string]*Channel)}
	context.AfterFunc(ctx, h.Close)
	return h
}

// Close stops admission and signals all handlers to disconnect.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	if h.stats.Active == 0 {
		close(h.drained)
	}
	for _, ch := range h.channels {
		for s := range ch.members {
			ch.remove(s)
		}
		ch.history = nil
	}
}

// Shutdown stops admission and waits for handlers to release their connections.
// This includes hijacked WebSockets outside http.Server.Shutdown.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.Close()
	select {
	case <-h.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Public explicitly permits anyone to subscribe.
func Public(*http.Request) bool { return true }

// Channel is a single ordered broadcast stream with its own replay window.
type Channel struct {
	hub         *Hub
	name, epoch string
	allow       func(*http.Request) bool
	members     map[*subscriber]struct{}
	history     []event
	seq         uint64
}

// Channel declares a unique name and a mandatory access check. The check
// runs at admission, on heartbeats and before incoming WebSocket commands.
func (h *Hub) Channel(name string, allow func(*http.Request) bool) *Channel {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !namePattern.MatchString(name) || allow == nil || h.channels[name] != nil || h.closed {
		panic("realtime: invalid channel, duplicate name or missing access policy")
	}
	c := &Channel{hub: h, name: name, epoch: rand.Text(), allow: allow, members: make(map[*subscriber]struct{}), history: make([]event, h.opts.History)}
	h.channels[name] = c
	return c
}

type event struct {
	id   string
	wire []byte
}

func (c *Channel) id(n uint64) string { return c.epoch + "." + strconv.FormatUint(n, 10) }
func (c *Channel) event(kind string, seq uint64, data []byte) event {
	id := c.id(seq)
	// Channel names, control types and cursors use restricted ASCII alphabets.
	wire := make([]byte, 0, len(c.name)+len(id)+len(kind)+len(data)+48)
	wire = append(wire, `{"channel":"`...)
	wire = append(wire, c.name...)
	wire = append(wire, `","id":"`...)
	wire = append(wire, id...)
	wire = append(wire, `","type":"`...)
	wire = append(wire, kind...)
	wire = append(wire, '"')
	if data != nil {
		wire = append(wire, `,"data":`...)
		wire = append(wire, data...)
	}
	return event{id, append(wire, '}')}
}

// Publish encodes once for all listeners. A full queue disconnects only
// that listener. Publishing never waits on network I/O.
func (c *Channel) Publish(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	h := c.hub
	if len(data) > h.opts.MaxBytes {
		return ErrTooLarge
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	c.seq++
	e := c.event("message", c.seq, data)
	c.history[(c.seq-1)%uint64(len(c.history))] = e
	h.stats.Published++
	for s := range c.members {
		select {
		case s.queue <- e:
		default:
			s.slow = true
			h.stats.Slow++
			c.remove(s)
		}
	}
	return nil
}

type subscriber struct {
	queue chan event
	done  chan struct{}
	slow  bool // read only after done closes
}

// Attach before releasing the history lock so no live event can overtake replay.
func (c *Channel) subscribe(after string) (*subscriber, []event, error) {
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, nil, ErrClosed
	}
	if h.stats.Active >= h.opts.MaxConnections {
		h.stats.Rejected++
		return nil, nil, ErrFull
	}
	s := &subscriber{queue: make(chan event, h.opts.Queue), done: make(chan struct{})}
	c.members[s] = struct{}{}
	h.stats.Active++
	start := c.seq
	kind := "ready"
	if after != "" {
		prefix := c.epoch + "."
		n, err := strconv.ParseUint(strings.TrimPrefix(after, prefix), 10, 64)
		if err != nil || c.id(n) != after || n > c.seq || c.seq-n > uint64(len(c.history)) {
			kind = "reset"
		} else {
			start = n
		}
	}
	replay := make([]event, 1, 1+c.seq-start)
	replay[0] = c.event(kind, start, nil)
	for n := start; n < c.seq; n++ {
		replay = append(replay, c.history[n%uint64(len(c.history))])
	}
	return s, replay, nil
}

func (c *Channel) remove(s *subscriber) {
	if _, ok := c.members[s]; ok {
		delete(c.members, s)
		close(s.done)
	}
}

func (c *Channel) release(s *subscriber) {
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	c.remove(s)
	h.stats.Active--
	if h.closed && h.stats.Active == 0 {
		close(h.drained)
	}
}
