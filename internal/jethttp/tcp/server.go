// Package tcp hosts the experimental JetHTTP profile on bounded TCP sockets.
// It deliberately has no net/http dependency, alternate parser or handoff.
package tcp

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"shanraq.com/internal/jethttp"
)

// Reply is a complete JSON result. Body is borrowed until the next request.
type Reply struct {
	Status int
	ID     string
	Body   []byte
}
type Handler func(jethttp.Request) Reply

// Server is single use. Policy contains trusted, precompiled response
// headers. NewHandler returns a connection-local application adapter.
type Server struct {
	Policy     string
	NewHandler func(context.Context) Handler
	api        *api
	mu         sync.Mutex
	ln         net.Listener
	closed     bool
	active     map[net.Conn]context.CancelFunc
}

func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed || s.ln != nil || (s.NewHandler == nil) == (s.api == nil) {
		s.mu.Unlock()
		ln.Close()
		return net.ErrClosed
	}
	s.ln = ln
	s.active = make(map[net.Conn]context.CancelFunc)
	s.mu.Unlock()
	defer s.Close()
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		s.mu.Lock()
		if s.closed || len(s.active) >= 512 {
			s.mu.Unlock()
			c.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.active[c] = cancel
		s.mu.Unlock()
		go s.serveConn(ctx, c)
	}
}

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

func (s *Server) serveConn(ctx context.Context, c net.Conn) {
	defer func() {
		s.mu.Lock()
		if cancel := s.active[c]; cancel != nil {
			cancel()
		}
		delete(s.active, c)
		s.mu.Unlock()
		c.Close()
		// An application panic can only terminate this connection.
		recover()
	}()
	var handle Handler
	if s.api == nil {
		handle = s.NewHandler(ctx)
	}
	var buf [jethttp.MaxHeader]byte
	var frame encoder
	n, from := 0, 0
	deadline := time.Now()
	if c.SetDeadline(deadline.Add(5*time.Second)) != nil {
		return
	}
	first := true
	var readErr error
	for {
		end := jethttp.End(buf[:n], from)
		if end == 0 {
			if readErr != nil {
				return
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
			reject(c)
			return
		}
		var req jethttp.Request
		var ok bool
		var method string
		var size int
		if s.api == nil {
			req, ok = jethttp.Parse(buf[:end])
		} else {
			req, method, size, ok = jethttp.ParseAPI(buf[:end])
		}
		if !ok {
			reject(c)
			return
		}
		if first || time.Since(deadline) >= time.Second {
			first = false
			deadline = time.Now()
			if c.SetDeadline(deadline.Add(15*time.Second)) != nil {
				return
			}
		}
		var reply Reply
		policy := s.Policy
		if s.api == nil {
			reply = handle(req)
			if reply.Status >= 400 {
				policy = "Cache-Control: no-store\r\n" + policy
			}
		} else {
			body, used, err := readBody(c, buf[end:n], size, readErr)
			if err != nil {
				reject(c)
				return
			}
			end += used
			var allow string
			reply, allow = s.api.dispatch(ctx, req, method, body)
			if allow != "" {
				policy += "Allow: " + allow + "\r\n"
			}
		}
		out := frame.encode(reply, policy, req.Head)
		if len(out) == 0 {
			return
		}
		if wrote, err := c.Write(out); err != nil || wrote != len(out) {
			return
		}
		n = copy(buf[:], buf[end:n])
		from = 0
	}
}

func reject(c net.Conn) {
	_, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
}

type encoder struct {
	data, date []byte
	second     int64
}

func (f *encoder) encode(r Reply, policy string, head bool) []byte {
	if len(r.ID) != 26 || len(r.Body) > 64<<10 {
		return nil
	}
	for i := range len(r.ID) {
		c := r.ID[i]
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return nil
		}
	}
	now := time.Now()
	if now.Unix() != f.second || f.date == nil {
		f.second = now.Unix()
		f.date = now.UTC().AppendFormat(f.date[:0], "Mon, 02 Jan 2006 15:04:05 GMT")
	}
	if f.data == nil {
		f.data = make([]byte, 0, 512)
	}
	b := f.data[:0]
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
	if r.Status == 204 {
		b = append(b, "X-Request-Id: "...)
		b = append(b, r.ID...)
		f.data = append(b, "\r\n\r\n"...)
		return f.data
	}
	b = append(b, "Content-Type: application/json\r\nX-Request-Id: "...)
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
