package readhttp

import (
	"bufio"
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// A connection may remember one canonical, public header block. Never
// remember targets, cookies, authorization, custom headers or framing.
// The next request must match every header byte, including the final CRLF.
type headerBlock struct {
	wire    string
	host    string
	literal string // last registered exact path, without query or wildcard values
	fields  [4]struct{ key, value string }
	n       int
	spare   *http.Request
}

func (h *headerBlock) learn(r *http.Request) {
	h.learnWire(r, nil)
}

func (h *headerBlock) learnWire(r *http.Request, raw []byte) {
	if h.wire != "" || r.Close || len(r.Header) > len(h.fields) {
		return
	}
	size := len(r.Host)
	for key, values := range r.Header {
		switch key {
		case "User-Agent", "Accept", "Accept-Encoding", "Accept-Language":
		default:
			return
		}
		if len(values) != 1 {
			return
		}
		size += len(key) + len(values[0])
	}
	if size > 1024 {
		return
	}
	if raw != nil {
		if !canonicalFields(raw, r) {
			return
		}
		h.wire = string(raw)
	} else {
		var b strings.Builder
		b.Grow(size + 32)
		b.WriteString("Host: ")
		b.WriteString(r.Host)
		b.WriteString("\r\n")
		if err := r.Header.Write(&b); err != nil {
			return
		}
		b.WriteString("\r\n")
		h.wire = b.String()
	}
	h.host = r.Host
	for key, values := range r.Header {
		h.fields[h.n].key = key
		h.fields[h.n].value = values[0]
		h.n++
	}
}

// A requestMatch borrows target until the next reader operation. It must never
// escape to a handler or be stored in the connection's header block.
type requestMatch struct {
	method  string
	target  []byte
	pathEnd int // -1 delegates path decoding to net/url
}

// Only slash and RFC 3986 unreserved bytes can bypass net/url decoding.
var simplePathByte = func() [256]bool {
	var table [256]bool
	for _, c := range []byte("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/-._~") {
		table[c] = true
	}
	return table
}()

// scan checks one buffered GET or HEAD without consuming input or allocating.
// A changed or partial header block always goes through the ordinary parser.
func (h *headerBlock) scan(buf []byte) (requestMatch, int) {
	const version = " HTTP/1.1\r\n"
	var m requestMatch
	switch {
	case bytes.HasPrefix(buf, []byte("GET /")):
		m.method = http.MethodGet
	case bytes.HasPrefix(buf, []byte("HEAD /")):
		m.method = http.MethodHead
	default:
		return requestMatch{}, 0
	}
	start := len(m.method) + 1
	end := bytes.IndexByte(buf[start:], ' ')
	if end < 0 || h.wire == "" {
		return requestMatch{}, 0
	}
	end += start
	tail := end + len(version)
	size := tail + len(h.wire)
	if size > len(buf) || string(buf[end:tail]) != version || string(buf[tail:size]) != h.wire {
		return requestMatch{}, 0
	}
	m.target = buf[start:end]
	m.pathEnd = len(m.target)
	for i, c := range m.target {
		if simplePathByte[c] {
			continue
		}
		if c <= ' ' || c == 0x7f {
			return requestMatch{}, 0
		}
		// Query bytes stay opaque, including further '?'. Still check
		// for controls throughout the target, even on the decoding path.
		if m.pathEnd == len(m.target) {
			if c == '?' {
				m.pathEnd = i
			} else {
				m.pathEnd = -1
			}
		}
	}
	return m, size
}

var errUnsupported = errors.New("readhttp: unsupported request")

// Only admitted requests can populate the block. An exact match has
// the same validated host and public fields, no body or framing, and
// scan checks the method, target and protocol on every request.
func (h *headerBlock) peek(br *bufio.Reader) (requestMatch, int, error) {
	if h.wire == "" {
		return requestMatch{}, 0, nil
	}
	if _, err := br.Peek(1); err != nil {
		return requestMatch{}, 0, err
	}
	buf, _ := br.Peek(br.Buffered())
	m, size := h.scan(buf)
	return m, size, nil
}

func (h *headerBlock) consume(br *bufio.Reader, m requestMatch, size int) (*http.Request, error) {
	if size != 0 {
		if r := h.request(m); r != nil {
			_, err := br.Discard(size)
			return r, err
		}
	}
	r, err := http.ReadRequest(br)
	if err != nil {
		return nil, err
	}
	if !allowed(r) {
		return nil, errUnsupported
	}
	h.learn(r)
	return r, nil
}

type simpleRequest struct {
	http.Request
	u url.URL
}

// Keep the common Host-only and one/two-field requests in smaller
// allocation classes. Each header still owns its mutable value slice.
func requestStorage[T any](n int) (*T, []string) {
	switch {
	case n == 0:
		return new(T), nil
	case n <= 2:
		r := new(struct {
			request T
			values  [2]string
		})
		return &r.request, r.values[:]
	default:
		r := new(struct {
			request T
			values  [4]string
		})
		return &r.request, r.values[:]
	}
}

// Keep at most one unexposed request for this exact public header block.
// Drop every reference to the target before waiting for more input.
func (h *headerBlock) release(r *http.Request) {
	r.RequestURI = ""
	*r.URL = url.URL{}
	h.spare = r
}

// Copy the target once. Simple paths share that immutable string with
// RequestURI and keep their URL in the request's own allocation.
func (h *headerBlock) request(m requestMatch) *http.Request {
	// A complete byte match may borrow the registered string. This is
	// only a storage shortcut. ServeMux still checks every request.
	uri := h.literal
	if uri == "" || uri != string(m.target) {
		uri = string(m.target)
	}
	var req *http.Request
	var values []string
	if m.pathEnd < 0 {
		u, err := url.ParseRequestURI(uri)
		if err != nil {
			return nil
		}
		req, values = requestStorage[http.Request](h.n)
		req.URL = u
	} else {
		if h.spare != nil {
			req, h.spare = h.spare, nil
		} else {
			full, slots := requestStorage[simpleRequest](h.n)
			req, values = &full.Request, slots
			req.URL = &full.u
		}
		req.URL.Path = uri[:m.pathEnd]
		if m.pathEnd < len(uri) {
			req.URL.RawQuery = uri[m.pathEnd+1:]
			req.URL.ForceQuery = req.URL.RawQuery == ""
		}
	}
	req.Method, req.RequestURI, req.Host = m.method, uri, h.host
	if req.Header != nil {
		return req
	}
	req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/1.1", 1, 1
	req.Body = http.NoBody
	req.Header = make(http.Header, h.n)
	for i := range h.n {
		f := h.fields[i]
		values[i] = f.value
		req.Header[f.key] = values[i : i+1 : i+1]
	}
	return req
}
