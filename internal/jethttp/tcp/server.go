// Package tcp hosts the JetHTTP engine on bounded TCP sockets.
// It owns each connection from accept through close.
package tcp

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"shanraq.com/internal/jethttp"
)

// Reply is a complete bounded result. Body is read-only. Copy before retaining or modifying it, including in middleware.
type Reply struct {
	Status int
	media  mediaType
	// RetryAfterSeconds sets a numeric Retry-After on 429 and 503 only. Zero omits it.
	RetryAfterSeconds uint32
	ID                string
	Body              []byte
}

// IsJSON distinguishes JSON replies from pages and static assets.
func (r Reply) IsJSON() bool { return r.media == 0 && r.Status != 204 }

type Handler func(jethttp.Request) Reply

// Server is single use. Policy contains trusted, precompiled response
// headers. NewHandler returns a connection-local application adapter.
type Server struct {
	Policy     string
	NewHandler func(context.Context) Handler
	api        *api
	website    *WebOptions
	mu         sync.Mutex
	ln         net.Listener
	options    *Options
	parser     jethttp.HeaderParser
	slots      chan struct{}
	draining   atomic.Bool
	stopping   chan struct{}
	done       chan struct{}
	active     map[net.Conn]*connection
}

type connection struct {
	page   pageScratch
	cancel context.CancelFunc
	busy   atomic.Bool
}

func (s *Server) Serve(ln net.Listener) error {
	if ln == nil {
		return net.ErrClosed
	}
	s.mu.Lock()
	if s.draining.Load() || s.ln != nil || (s.website == nil && (s.NewHandler == nil) == (s.api == nil)) {
		s.mu.Unlock()
		ln.Close()
		return net.ErrClosed
	}
	s.ln = ln
	s.stopping = make(chan struct{})
	s.active = make(map[net.Conn]*connection)
	s.mu.Unlock()
	limit := 512
	if s.options != nil {
		limit = s.options.MaxConnections
	} else if s.website != nil && s.website.MaxConnections > 0 {
		limit = s.website.MaxConnections
	}
	var delay time.Duration
	for {
		c, err := ln.Accept()
		if err != nil {
			if s.draining.Load() {
				return net.ErrClosed
			}
			// A transient accept failure must not interrupt admitted work.
			// Wait for capacity without spinning or delaying shutdown.
			if retryAccept(err) {
				delay = min(time.Second, max(5*time.Millisecond, 2*delay))
				select {
				case <-s.stopping:
					return net.ErrClosed
				case <-time.After(delay):
					continue
				}
			}
			s.Close()
			return err
		}
		delay = 0
		s.mu.Lock()
		if s.draining.Load() || len(s.active) >= limit {
			s.mu.Unlock()
			c.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		state := &connection{cancel: cancel}
		s.active[c] = state
		s.mu.Unlock()
		go s.serveConn(ctx, c, state)
	}
}

func retryAccept(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ECONNRESET)
}

// Shutdown stops admission, closes idle sockets and lets admitted requests
// finish writing. The caller's deadline forces cancellation and socket close.
func (s *Server) Shutdown(ctx context.Context) error {
	done := s.stop(false)
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.Close()
		return ctx.Err()
	}
}

func (s *Server) Close() error {
	s.stop(true)
	return nil
}

func (s *Server) stop(force bool) <-chan struct{} {
	s.mu.Lock()
	var ln net.Listener
	if !s.draining.Swap(true) {
		ln = s.ln
		if s.stopping != nil {
			close(s.stopping)
		}
		s.done = make(chan struct{})
		if len(s.active) == 0 {
			close(s.done)
		}
	}
	done := s.done
	closing := make(map[net.Conn]*connection)
	for c, state := range s.active {
		if force || !state.busy.Load() {
			closing[c] = state
		}
	}
	s.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	for c, state := range closing {
		state.cancel()
		c.Close()
	}
	return done
}

func (s *Server) serveConn(ctx context.Context, c net.Conn, state *connection) {
	defer func() {
		// An application panic can only terminate this connection.
		recover()
		if state.cancel != nil {
			state.cancel()
		}
		c.Close()
		s.mu.Lock()
		delete(s.active, c)
		if s.done != nil && len(s.active) == 0 {
			close(s.done)
		}
		s.mu.Unlock()
	}()
	if s.website != nil {
		s.serveWeb(ctx, c, state)
		return
	}
	var handle Handler
	if s.api == nil {
		handle = s.NewHandler(ctx)
	}
	var buf [jethttp.MaxHeader]byte
	var frame encoder
	var ids requestIDs
	n, from := 0, 0
	deadline := time.Now()
	o := s.options
	headerTimeout := 5 * time.Second
	if o != nil {
		headerTimeout = o.HeaderTimeout
		if o.Polling {
			ids.parent = ctx
		}
	}
	if c.SetDeadline(deadline.Add(headerTimeout)) != nil {
		return
	}
	first := true
	var readErr error
	var requests int
	var writeAt, idleAt time.Time
	for {
		var end int
		if n != 0 {
			end = jethttp.End(buf[:n], from)
		}
		if end == 0 {
			if readErr != nil {
				return
			}
			if o != nil && !first && n > 0 && from == 0 {
				idleAt = time.Time{}
				if c.SetReadDeadline(time.Now().Add(o.HeaderTimeout)) != nil {
					return
				}
			}
			from = n
			var got int
			got, readErr = c.Read(buf[n:])
			if got == 0 {
				return
			}
			n += got
			continue
		}
		if end < 0 {
			s.reject(c)
			return
		}
		var req jethttp.Request
		var ok bool
		var method string
		var size int
		var fields jethttp.Fields
		if s.api == nil {
			req, ok = jethttp.Parse(buf[:end])
		} else if o != nil {
			req, method, size, ok = s.parser.Parse(buf[:end], &fields, o.BrowserReads)
		} else {
			req, method, size, ok = jethttp.ParseAPI(buf[:end])
		}
		if !ok {
			s.reject(c)
			return
		}
		if o != nil {
			first = false
			if size > n-end {
				idleAt = time.Time{}
				if c.SetReadDeadline(time.Now().Add(o.BodyTimeout)) != nil {
					return
				}
			}
		} else if first || time.Since(deadline) >= time.Second {
			first = false
			deadline = time.Now()
			if c.SetDeadline(deadline.Add(15*time.Second)) != nil {
				return
			}
		}
		var reply Reply
		policy := s.Policy
		if s.api == nil {
			state.busy.Store(true)
			if s.draining.Load() {
				return
			}
			reply = handle(req)
			if reply.Status >= 400 {
				policy = "Cache-Control: no-store\r\n" + policy
			}
		} else {
			body, used, err := readBody(c, buf[end:n], size, readErr)
			if err != nil {
				s.reject(c)
				return
			}
			end += used
			var allow string
			// Publish busy before checking drain. Either shutdown sees this
			// request, or the handler will never be entered.
			state.busy.Store(true)
			if s.draining.Load() {
				return
			}
			if o == nil {
				reply, allow = s.api.dispatch(ctx, req, method, body)
			} else {
				reply, allow = s.admit(ctx, req, method, body, &fields, &ids, &state.page)
			}
			if reply.Status == 401 {
				policy += "WWW-Authenticate: Bearer\r\n"
			}
			if reply.Status == 503 {
				fields.Close = true
			}
			if allow != "" {
				policy += "Allow: " + allow + "\r\n"
			}
		}
		requests++
		closeAfter := fields.Close || s.draining.Load() || (o != nil && requests == o.MaxRequests)
		if closeAfter {
			policy += "Connection: close\r\n"
		}
		now := time.Now()
		out := frame.encodeAt(reply, policy, req.Head, now)
		state.page.releaseLarge()
		if len(out) == 0 {
			return
		}
		if o != nil && refresh(now.Sub(writeAt), o.WriteTimeout) {
			writeAt = now
			if c.SetWriteDeadline(writeAt.Add(o.WriteTimeout)) != nil {
				return
			}
		}
		if o != nil && o.BatchReads && end < n && !closeAfter && reply.Status == 200 && (method == "GET" || method == "HEAD") {
			extra, count, closeGroup := s.appendReads(ctx, &frame, &ids, &state.page, buf[end:n], requests, writeAt)
			end += extra
			requests += count
			closeAfter = closeGroup
			out = frame.data
		}
		if wrote, err := c.Write(out); err != nil || wrote != len(out) {
			return
		}
		state.busy.Store(false)
		if closeAfter || s.draining.Load() {
			return
		}
		frame.afterWrite()
		n -= end
		if n > 0 {
			copy(buf[:n], buf[end:end+n])
		}
		if o != nil {
			if n > 0 {
				idleAt = time.Time{}
				if c.SetReadDeadline(time.Now().Add(o.HeaderTimeout)) != nil {
					return
				}
			} else if refresh(time.Since(idleAt), o.IdleTimeout) {
				idleAt = time.Now()
				if c.SetReadDeadline(idleAt.Add(o.IdleTimeout)) != nil {
					return
				}
			}
		}
		from = 0
	}
}

// The connection stays busy until the group is written. Incomplete,
// malformed and non-read requests remain untouched for the main loop.
// Never read more bytes or reset the first response's write deadline here.
func (s *Server) appendReads(ctx context.Context, frame *encoder, ids *requestIDs, page *pageScratch, buf []byte, requests int, writeAt time.Time) (used, count int, closeAfter bool) {
	o := s.options
	for count < 7 && used < len(buf) && len(frame.data) <= 4096 {
		n := jethttp.End(buf[used:], 0)
		if n <= 0 {
			break
		}
		var fields jethttp.Fields
		req, method, size, ok := s.parser.Parse(buf[used:used+n], &fields, o.BrowserReads)
		if !ok || size != 0 || (method != "GET" && method != "HEAD") || s.draining.Load() || time.Since(writeAt) >= o.WriteTimeout/2 {
			break
		}
		reply, allow := s.admit(ctx, req, method, nil, &fields, ids, page)
		used += n
		count++
		closeAfter = fields.Close || reply.Status == 503 || s.draining.Load() || requests+count == o.MaxRequests
		policy := s.Policy
		if reply.Status == 401 {
			policy += "WWW-Authenticate: Bearer\r\n"
		}
		if allow != "" {
			policy += "Allow: " + allow + "\r\n"
		}
		if closeAfter {
			policy += "Connection: close\r\n"
		}
		out := frame.appendAt(reply, policy, req.Head, time.Now())
		page.releaseLarge()
		if out == nil {
			return used, count, true
		}
		if closeAfter || reply.Status != 200 {
			break
		}
	}
	return
}

// Reuse an earlier idle/write deadline for at most 1% of its budget.
// This never extends a timeout. Short deadlines and header/body reads
// are always armed individually.
func refresh(elapsed, timeout time.Duration) bool {
	return timeout < time.Second || elapsed >= min(timeout/100, 50*time.Millisecond)
}

func (s *Server) admit(ctx context.Context, req jethttp.Request, method string, body []byte, f *jethttp.Fields, ids *requestIDs, page *pageScratch) (Reply, string) {
	if s.slots != nil {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			return Reply{Status: 503, ID: ids.next(), Body: []byte(`{"error":"busy"}`)}, ""
		}
	}
	return s.api.run(ctx, req, method, body, f, s.options, ids, page)
}

func (s *Server) reject(c net.Conn) {
	if o := s.options; o != nil && c.SetWriteDeadline(time.Now().Add(o.WriteTimeout)) != nil {
		return
	}
	_, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
}

// Check raw handler IDs as well as application responses before writing a header.
var idAlphabet = func() (valid [256]bool) {
	for _, c := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567" {
		valid[c] = true
	}
	return
}()

type encoder struct {
	data, date  []byte
	second      int64
	smallWrites uint8
	trimmed     bool
}

// Keep capacity across bursts. Drop a large frame after eight
// small writes. If it grows again, wait for 128 consecutive small writes
// to avoid repeated allocations on mixed streams. A batch is one write.
// The socket has consumed the bytes before this runs.
func (f *encoder) afterWrite() {
	if cap(f.data) <= 16<<10 {
		return
	}
	if len(f.data) > 4<<10 {
		f.smallWrites = 0
		return
	}
	f.smallWrites++
	if f.smallWrites == 128 || (!f.trimmed && f.smallWrites == 8) {
		f.trimmed = true
		f.data = nil
		f.smallWrites = 0
	}
}

func (f *encoder) encodeAt(r Reply, policy string, head bool, now time.Time) []byte {
	f.data = f.data[:0]
	return f.appendAt(r, policy, head, now)
}

func (f *encoder) appendAt(r Reply, policy string, head bool, now time.Time) []byte {
	if len(r.ID) != 26 || len(r.Body) > 64<<10 {
		return nil
	}
	for i := range len(r.ID) {
		c := r.ID[i]
		if !idAlphabet[c] {
			return nil
		}
	}
	if now.Unix() != f.second || f.date == nil {
		f.second = now.Unix()
		f.date = now.UTC().AppendFormat(f.date[:0], "Mon, 02 Jan 2006 15:04:05 GMT")
	}
	if f.data == nil {
		f.data = make([]byte, 0, 512)
	}
	b := f.data
	switch r.Status {
	case 200:
		b = append(b, "HTTP/1.1 200 OK\r\n"...)
	case 201:
		b = append(b, "HTTP/1.1 201 Created\r\n"...)
	case 204:
		if len(r.Body) != 0 {
			return nil
		}
		b = append(b, "HTTP/1.1 204 No Content\r\n"...)
	case 400:
		b = append(b, "HTTP/1.1 400 Bad Request\r\n"...)
	case 401:
		b = append(b, "HTTP/1.1 401 Unauthorized\r\n"...)
	case 403:
		b = append(b, "HTTP/1.1 403 Forbidden\r\n"...)
	case 429:
		b = append(b, "HTTP/1.1 429 Too Many Requests\r\n"...)
	case 405:
		b = append(b, "HTTP/1.1 405 Method Not Allowed\r\n"...)
	case 409:
		b = append(b, "HTTP/1.1 409 Conflict\r\n"...)
	case 422:
		b = append(b, "HTTP/1.1 422 Unprocessable Content\r\n"...)
	case 503:
		b = append(b, "HTTP/1.1 503 Service Unavailable\r\n"...)
	case 421:
		b = append(b, "HTTP/1.1 421 Misdirected Request\r\n"...)
	case 404:
		b = append(b, "HTTP/1.1 404 Not Found\r\n"...)
	case 500:
		b = append(b, "HTTP/1.1 500 Internal Server Error\r\n"...)
	default:
		return nil
	}
	b = append(b, "Date: "...)
	b = append(b, f.date...)
	b = append(b, "\r\n"...)
	b = append(b, policy...)
	if r.RetryAfterSeconds != 0 && (r.Status == 429 || r.Status == 503) {
		b = append(b, "Retry-After: "...)
		b = strconv.AppendUint(b, uint64(r.RetryAfterSeconds), 10)
		b = append(b, "\r\n"...)
	}
	if r.Status == 204 {
		b = append(b, "X-Request-Id: "...)
		b = append(b, r.ID...)
		f.data = append(b, "\r\n\r\n"...)
		return f.data
	}
	if r.media == 0 {
		b = append(b, "Content-Type: application/json\r\n"...)
	} else {
		b = append(b, mediaHeaders[r.media]...)
	}
	b = append(b, "X-Request-Id: "...)
	b = append(b, r.ID...)
	b = append(b, "\r\nContent-Length: "...)
	b = strconv.AppendInt(b, int64(len(r.Body)), 10)
	b = append(b, "\r\n\r\n"...)
	if !head {
		b = append(b, r.Body...)
	}
	f.data = b
	return b
}
