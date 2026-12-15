package readhttp

import (
	"bufio"
	"bytes"
	"net/http"
	"net/url"
	"strings"
)

// A connection may remember one canonical, public header block. Never
// remember targets, cookies, authorization, custom headers or framing.
// The next request must match every header byte, including the final CRLF.
type headerBlock struct {
	wire   string
	host   string
	fields [4]struct{ key, value string }
	n      int
}

func (h *headerBlock) learn(r *http.Request) {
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
	h.host = r.Host
	for key, values := range r.Header {
		h.fields[h.n].key = key
		h.fields[h.n].value = values[0]
		h.n++
	}
}

// Any change or incomplete read leaves the stream untouched for ReadRequest.
// Use the standard URL parser even on a hit. Each handler owns its request,
// URL, header map and mutable slices independently of the connection.
func (h *headerBlock) read(br *bufio.Reader) (*http.Request, error) {
	if h.wire != "" {
		if _, err := br.Peek(1); err != nil {
			return nil, err
		}
		buf, _ := br.Peek(br.Buffered())
		line, tail, ok := bytes.Cut(buf, []byte("\r\n"))
		if ok && len(tail) >= len(h.wire) && string(tail[:len(h.wire)]) == h.wire {
			if r := h.request(line); r != nil {
				_, err := br.Discard(len(line) + 2 + len(h.wire))
				return r, err
			}
		}
	}
	return http.ReadRequest(br)
}

func (h *headerBlock) request(line []byte) *http.Request {
	method, target, ok := bytes.Cut(line, []byte(" "))
	if !ok || (string(method) != "GET" && string(method) != "HEAD") {
		return nil
	}
	target, ok = bytes.CutSuffix(target, []byte(" HTTP/1.1"))
	if !ok || len(target) == 0 || target[0] != '/' || bytes.IndexByte(target, ' ') >= 0 {
		return nil
	}
	uri := string(target)
	u, err := url.ParseRequestURI(uri)
	if err != nil {
		return nil
	}
	req := new(struct {
		http.Request
		values [4]string
	})
	req.Method = http.MethodGet
	if string(method) == http.MethodHead {
		req.Method = http.MethodHead
	}
	req.RequestURI, req.URL, req.Host = uri, u, h.host
	req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/1.1", 1, 1
	req.Body = http.NoBody
	req.Header = make(http.Header, h.n)
	for i := range h.n {
		f := h.fields[i]
		req.values[i] = f.value
		req.Header[f.key] = req.values[i : i+1 : i+1]
	}
	return &req.Request
}
