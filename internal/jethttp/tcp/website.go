package tcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"shanraq.com/internal/jethttp"
)

// The website listener accepts browser metadata and fixed-length forms.
// The CRUD profile keeps its smaller buffer and closed header allowlist.
type WebRequest struct {
	Method, Host, RemoteAddr, ID string
	URL                          *url.URL
	Header                       textproto.MIMEHeader
	Body                         []byte
	Param                        string
	ctx                          context.Context
}

func (r *WebRequest) Context() context.Context { return r.ctx }

// WithContext makes a shallow copy for the downstream handler.
// Body, URL and Header remain scoped to the original request.
func (r *WebRequest) WithContext(ctx context.Context) *WebRequest {
	if ctx == nil {
		panic("jethttp: nil request context")
	}
	copy := *r
	copy.ctx = ctx
	return &copy
}

type WebOptions struct {
	Hosts          []string
	MaxBody        int
	MaxConnections int
	RequestTimeout time.Duration
	Socket         func(net.Conn, *WebRequest)
	Dispatch       func(io.Writer, *WebRequest, bool) error
}

// Draining lets the browser encoder announce a pending shutdown at the
// moment it commits headers, including when the handler starts a stream.
func Draining(s *Server) bool { return s != nil && s.draining.Load() }

func NewWebsite(o WebOptions) (*Server, error) {
	if o.RequestTimeout == 0 {
		o.RequestTimeout = 30 * time.Second
	}
	if o.RequestTimeout < 0 || o.MaxConnections < 0 || (o.Dispatch == nil) == (o.Socket == nil) || len(o.Hosts) == 0 || o.MaxBody < 0 || o.MaxBody > 32<<20 {
		return nil, errors.New("jethttp: invalid website options")
	}
	for _, h := range o.Hosts {
		if !jethttp.ValidAuthority(h) {
			return nil, errors.New("jethttp: invalid website authority")
		}
	}
	o.Hosts = slices.Clone(o.Hosts)
	return &Server{website: &o}, nil
}

// Accept only Upgrade and an optional keep-alive token, in either order.
func socketConnection(value string) bool {
	var upgrade, keep bool
	for token := range strings.SplitSeq(value, ",") {
		switch strings.TrimSpace(token) {
		case "upgrade":
			if upgrade {
				return false
			}
			upgrade = true
		case "keep-alive":
			if keep {
				return false
			}
			keep = true
		default:
			return false
		}
	}
	return upgrade
}

func parseWebsite(b []byte, maxBody int, socket bool) (*WebRequest, int, bool) {
	if !bytes.HasSuffix(b, []byte("\r\n\r\n")) {
		return nil, 0, true
	}
	line, rest, _ := strings.Cut(string(b), "\r\n")
	method, left, _ := strings.Cut(line, " ")
	target, version, _ := strings.Cut(left, " ")
	if version != "HTTP/1.1" || methodIndex(method) < 0 {
		return nil, 0, true
	}
	path, query, _ := strings.Cut(target, "?")
	// Browser directory indexes may end in one slash. Keep the original
	// path for dispatch and reject empty, dot and encoded segments.
	if !jethttp.LiteralPath(path) && (socket || len(path) < 3 || !strings.HasSuffix(path, "/") || !jethttp.LiteralPath(path[:len(path)-1])) {
		return nil, 0, true
	}
	for i := range query {
		if query[i] < 33 || query[i] > 126 || query[i] == '#' || query[i] == '\\' {
			return nil, 0, true
		}
	}
	if _, err := url.ParseQuery(query); err != nil {
		return nil, 0, true
	}
	h := make(textproto.MIMEHeader)
	for rest != "\r\n" {
		line, rest, _ = strings.Cut(rest, "\r\n")
		k, v, found := strings.Cut(line, ":")
		if !found || len(k) == 0 || len(h) >= 96 {
			return nil, 0, true
		}
		for i := range k {
			c := k[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return nil, 0, true
			}
		}
		for i := range v {
			if v[i] < 32 || v[i] == 127 {
				return nil, 0, true
			}
		}
		k = textproto.CanonicalMIMEHeaderKey(k)
		switch k {
		case "Upgrade":
			if !socket {
				return nil, 0, true
			}
		case "Transfer-Encoding", "Trailer", "Expect", "Proxy-Connection", "Content-Encoding":
			return nil, 0, true
		}
		if _, seen := h[k]; seen {
			return nil, 0, true
		}
		h.Set(k, strings.Trim(v, " "))
	}
	if !jethttp.ValidAuthority(h.Get("Host")) {
		return nil, 0, true
	}
	conn := strings.ToLower(h.Get("Connection"))
	if socket {
		_, hasLength := h["Content-Length"]
		if method != "GET" || hasLength || !strings.EqualFold(h.Get("Upgrade"), "websocket") || !socketConnection(conn) {
			return nil, 0, true
		}
	} else if conn != "" && conn != "keep-alive" && conn != "close" {
		return nil, 0, true
	}
	size := 0
	if raw, present := h["Content-Length"]; present {
		n, err := strconv.Atoi(raw[0])
		if err != nil || n < 0 || n > maxBody || strconv.Itoa(n) != raw[0] {
			return nil, 0, true
		}
		size = n
	}
	if size != 0 && (method == "GET" || method == "HEAD") {
		return nil, 0, true
	}
	return &WebRequest{Method: method, Host: h.Get("Host"), URL: &url.URL{Path: path, RawQuery: query}, Header: h}, size, conn == "close"
}

func (s *Server) serveWeb(ctx context.Context, c net.Conn, state *connection) {
	o := s.website
	buf := make([]byte, 16<<10)
	var ids requestIDs
	n := 0
	var readErr error
	for count := 1; count <= 1000; count++ {
		if c.SetReadDeadline(time.Now().Add(10*time.Second)) != nil {
			return
		}
		end := jethttp.HeaderEnd(buf[:n], 0, len(buf))
		for end == 0 {
			if readErr != nil {
				return
			}
			var got int
			got, readErr = c.Read(buf[n:])
			if got == 0 {
				return
			}
			end = jethttp.HeaderEnd(buf[:n+got], n, len(buf))
			n += got
		}
		if c.SetWriteDeadline(time.Now().Add(10*time.Second)) != nil {
			return
		}
		if end < 0 {
			s.reject(c)
			return
		}
		req, size, closeAfter := parseWebsite(buf[:end], o.MaxBody, o.Socket != nil)
		if req == nil {
			s.reject(c)
			return
		}
		if !slices.ContainsFunc(o.Hosts, func(h string) bool { return strings.EqualFold(h, req.Host) }) {
			Misdirected.Send(c)
			return
		}
		if o.Socket != nil {
			// Dedicated socket listener. A client must await 101 before sending data.
			if n != end || readErr != nil {
				s.reject(c)
				return
			}
			state.busy.Store(true)
			if s.draining.Load() {
				return
			}
			req.ctx = ctx
			req.RemoteAddr = c.RemoteAddr().String()
			req.ID = ids.next()
			o.Socket(c, req)
			return
		}
		body, used, complete := readBody(c, buf[end:n], size, &readErr)
		if !complete {
			return
		}
		req.Body = body
		end += used
		state.busy.Store(true)
		if s.draining.Load() {
			return
		}
		req.RemoteAddr = c.RemoteAddr().String()
		req.ID = ids.next()
		closeAfter = closeAfter || count == 1000 || (readErr != nil && end == n)
		if c.SetWriteDeadline(time.Now().Add(o.RequestTimeout)) != nil {
			return
		}
		if err := o.dispatch(ctx, c, req, closeAfter); err != nil || closeAfter {
			return
		}
		state.busy.Store(false)
		if s.draining.Load() {
			return
		}
		n = copy(buf, buf[end:n])
	}
}
func (o *WebOptions) dispatch(ctx context.Context, c net.Conn, r *WebRequest, closeAfter bool) error {
	scope, cancel := WithRequest(ctx, r.ID, o.RequestTimeout)
	defer cancel()
	r.ctx = scope
	return o.Dispatch(c, r, closeAfter)
}

func NewWebRequest(ctx context.Context) *WebRequest { return &WebRequest{ctx: ctx} }
