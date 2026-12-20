package readhttp

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"shanraq.com/internal/respond"
)

// NewNative uses the same handler for both transports. routes must be the
// ServeMux behind standard.Handler. Only bounded Shanraq GetJSON routes are
// eligible. The first other request transfers the entire connection to
// standard, including bytes already read from the socket. Use a fresh
// plain HTTP server dedicated to this listener.
func NewNative(standard *http.Server, routes *http.ServeMux) *Server {
	if standard == nil || standard.Handler == nil || routes == nil {
		panic("readhttp: expected a server, handler and routes")
	}
	return &Server{Handler: standard.Handler, native: &fallback{
		server: standard, routes: routes,
		queue: make(chan net.Conn), done: make(chan struct{}),
	}}
}

// NewMixed admits only routes explicitly marked by GetBoundedJSON.
// Unmarked lookups transfer before dispatch just like ordinary handlers.
func NewMixed(standard *http.Server, routes *http.ServeMux) *Server {
	s := NewNative(standard, routes)
	s.native.markedOnly = true
	return s
}

// One private listener feeds net/http without another TCP hop. Never send
// an already dispatched request to the other transport, even on failure.
type fallback struct {
	server     *http.Server
	routes     *http.ServeMux
	markedOnly bool
	publicAddr netip.AddrPort
	readers    sync.Pool
	addr       net.Addr
	queue      chan net.Conn
	done       chan struct{}
	once       sync.Once
}

func (f *fallback) Addr() net.Addr { return f.addr }

func (f *fallback) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}

func (f *fallback) Accept() (net.Conn, error) {
	select {
	case c := <-f.queue:
		return c, nil
	case <-f.done:
		return nil, net.ErrClosed
	}
}

// Borrow a reader only for the native probe. A successful handoff gives
// net/http ownership of the backing array through prefixedConn.prefix.
func (f *fallback) borrowReader(src io.Reader) *bufio.Reader {
	if f != nil {
		if br, ok := f.readers.Get().(*bufio.Reader); ok {
			br.Reset(src)
			return br
		}
	}
	return bufio.NewReader(src)
}

func (f *fallback) recycleReader(br *bufio.Reader) {
	// Drop all socket references and scrub the whole read-ahead buffer.
	// If bufio ever stops exposing its full capacity, skip reuse.
	br.Reset(nil)
	buf, err := br.Peek(0)
	if err == nil && cap(buf) == br.Size() {
		clear(buf[:cap(buf)])
		f.readers.Put(br)
	}
}

// Never consume bytes until the full first header block, route precedence
// and method are known. A partial or changed block goes to the ordinary
// parser with the complete original stream. No handler runs during probing.
func (f *fallback) lookup(p *requestStream, m requestMatch, n int) (*http.Request, int, error) {
	var r *http.Request
	if p.headers.wire == "" {
		if _, err := p.reader.Peek(1); err != nil {
			return nil, 0, err
		}
		buf, _ := p.reader.Peek(p.reader.Buffered())
		end := bytes.Index(buf, []byte("\r\n\r\n"))
		if end < 0 || !(bytes.HasPrefix(buf, []byte("GET ")) || bytes.HasPrefix(buf, []byte("HEAD "))) {
			return nil, 0, nil
		}
		// Cold connection only. Limit the probe to this header, never a body
		// or a second pipelined request.
		first, err := http.ReadRequest(bufio.NewReaderSize(bytes.NewReader(buf[:end+4]), end+4))
		if err != nil || !allowed(first) {
			return nil, 0, nil
		}
		// Clients such as Go's Transport write User-Agent before Accept-Encoding.
		// Remember their order only after checking each canonical field.
		_, raw, _ := bytes.Cut(buf[:end+4], []byte("\r\n"))
		p.headers.learnWire(first, raw)
		m, n = p.headers.scan(buf)
		r = first
	}
	if n == 0 || m.pathEnd < 1 {
		return nil, 0, nil
	}
	if r == nil {
		r = p.headers.request(m)
	}
	match := (respond.LookupMux{ServeMux: f.routes}).Match(r)
	if match.Route == nil || (f.markedOnly && !match.Route.Bounded) {
		return nil, 0, nil
	}
	p.scopes.input.Match = match
	if match.Route.Key == "" {
		// Remember only immutable registration data, never a client target.
		p.headers.literal = match.Route.Literal
	}
	_, err := p.reader.Discard(n)
	return r, n, err
}

// ReadRequest rejects duplicate Host fields. learn requires a single value
// per allowed field. Reject folding, extra whitespace and hidden framing.
func canonicalFields(raw []byte, r *http.Request) bool {
	for range len(r.Header) + 1 {
		line, rest, ok := bytes.Cut(raw, []byte("\r\n"))
		name, value, split := bytes.Cut(line, []byte(": "))
		if !ok || !split {
			return false
		}
		if string(name) == "Host" {
			if string(value) != r.Host {
				return false
			}
		} else if values := r.Header[string(name)]; len(values) != 1 || string(value) != values[0] {
			return false
		}
		raw = rest
	}
	return string(raw) == "\r\n"
}

// prefix belongs exclusively to net/http after the handoff. Read may be
// called with a destination much smaller than the bytes already buffered.
type prefixedConn struct {
	net.Conn
	readMu sync.Mutex
	prefix []byte
	owner  *Server
	once   sync.Once
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	// Preserve net.Conn's concurrent Read contract across the prefix.
	c.readMu.Lock()
	if len(c.prefix) == 0 {
		c.readMu.Unlock()
		return c.Conn.Read(p)
	}
	n := copy(p, c.prefix)
	c.prefix = c.prefix[n:]
	if len(c.prefix) == 0 {
		c.prefix = nil
	}
	c.readMu.Unlock()
	return n, nil
}

func (c *prefixedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.owner.mu.Lock()
		c.owner.open--
		c.owner.mu.Unlock()
	})
	return err
}

func (s *Server) transfer(c *connection, br *bufio.Reader) bool {
	if s.stopping.Load() || c.SetDeadline(time.Time{}) != nil {
		return false
	}
	buf, err := br.Peek(br.Buffered())
	if err != nil {
		return false
	}
	next := &prefixedConn{Conn: c.Conn, prefix: buf, owner: s}
	select {
	case s.native.queue <- next:
		return true
	case <-s.native.done:
		return false
	}
}
