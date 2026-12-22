package readhttp

import (
	"bufio"
	"net"
	"net/http"
)

const maxReplies = 8

// Only the connection worker owns these buffers. Allocate the writer
// lazily when a pair of public lookups can share a write.
type requestStream struct {
	probeBudget
	remote  string
	reader  *bufio.Reader
	headers headerBlock
	scopes  requestScopes
	public  *PublicMux
	out     *bufio.Writer
}

func (p *requestStream) dispatch(w *response, route *publicRoute, value string, m requestMatch, size int) bool {
	w.head = m.method == http.MethodHead
	p.public.dispatch(&p.scopes, w, route, value, &p.headers, m, p.remote)
	_, err := p.reader.Discard(size)
	return err == nil
}

func (p *requestStream) serveRequest(h http.Handler, w *response, r *http.Request, m requestMatch, size int) {
	r.RemoteAddr = p.remote
	w.head = r.Method == http.MethodHead
	if p.scopes.serve(h, w, r) && size != 0 && m.pathEnd >= 0 {
		p.headers.release(r)
	}
}

// Flush before any blocking read, fallback or return, including a panic
// in a subsequent callback. The outer loop keeps the connection busy.
func (p *requestStream) sendBatch(s *Server, c net.Conn, w *response) (keep bool) {
	defer func() {
		if p.out != nil && p.out.Flush() != nil {
			keep = false
		}
	}()
	for count := 1; count < maxReplies && p.reader.Buffered() > 0; count++ {
		if w.status != http.StatusOK || w.close || w.failed || w.wire.Len()+len(w.body) > smallLimit {
			break
		}
		buf, _ := p.reader.Peek(p.reader.Buffered())
		m, n := p.headers.scan(buf)
		if n == 0 {
			break
		}
		var r *http.Request
		var route *publicRoute
		var value string
		if s.native != nil {
			// scan matched a complete, previously admitted block. lookup
			// still checks route precedence and eligibility. A miss leaves
			// all unread bytes for handoff after flushing earlier replies.
			var err error
			r, _, err = s.native.lookup(p, m, n)
			if err != nil {
				return false
			}
			if r == nil {
				break
			}
		} else {
			route, value = p.public.match(m)
			if route == nil {
				break
			}
		}
		if s.stopping.Load() {
			break
		}
		if p.out == nil {
			p.out = bufio.NewWriterSize(c, 8<<10)
		}
		if !w.send(p.out, false) {
			return false
		}
		w.reset()
		if s.stopping.Load() {
			return false
		}
		if r != nil {
			p.serveRequest(s.Handler, w, r, m, n)
		} else if !p.dispatch(w, route, value, m, n) {
			return false
		}
	}
	if p.out != nil && p.out.Buffered() > 0 {
		// Allow space for Content-Length and a possible Connection: close.
		if w.wire.Len()+len(w.body)+64 <= p.out.Available() {
			return w.send(p.out, s.stopping.Load())
		}
		// Leave large bodies on the direct TCP vector path.
		if p.out.Flush() != nil {
			return false
		}
	}
	return w.send(c, s.stopping.Load())
}
