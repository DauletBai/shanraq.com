package web

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"time"

	"shanraq.com/internal/jethttp/tcp"
)

type Response struct {
	Code              int
	Body              *bytes.Buffer
	header            textproto.MIMEHeader
	page              []byte // immutable, private to DirectPage
	out               io.Writer
	server            *Server
	sent, head, close bool
	n                 int64
	err               error
}

func NewResponse(id string) *Response {
	w := &Response{Code: 200, Body: new(bytes.Buffer), header: make(textproto.MIMEHeader)}
	w.header.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'")
	w.header.Set("X-Frame-Options", "DENY")
	w.header.Set("X-Content-Type-Options", "nosniff")
	w.header.Set("X-Request-ID", id)
	w.header.Set("Referrer-Policy", "no-referrer")
	w.header.Set("Cache-Control", "no-store")
	return w
}
func (w *Response) Header() textproto.MIMEHeader { return w.header }
func (w *Response) WriteHeader(code int) {
	if !w.sent {
		w.Code = code
	}
}
func (w *Response) BytesWritten() int64 { return w.n + int64(w.Body.Len()+len(w.page)) }
func (w *Response) Failed() bool        { return w.err != nil }

const maxBufferedBody = 4 << 20

func (w *Response) Write(b []byte) (int, error) {
	if w.sent || w.err != nil || w.page != nil || len(b) > maxBufferedBody-w.Body.Len() {
		w.err = io.ErrShortWrite
		return 0, w.err
	}
	return w.Body.Write(b)
}

var phrases = map[int]string{200: "OK", 201: "Created", 202: "Accepted", 204: "No Content", 301: "Moved Permanently", 302: "Found", 303: "See Other", 304: "Not Modified", 400: "Bad Request", 401: "Unauthorized", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed", 409: "Conflict", 412: "Precondition Failed", 413: "Content Too Large", 415: "Unsupported Media Type", 421: "Misdirected Request", 422: "Unprocessable Content", 429: "Too Many Requests", 500: "Internal Server Error", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout"}

const maxResponseHeader = 16 << 10

// start validates the complete header before sending anything. A buffered
// response can use one vectored TCP write without joining the body to a copy.
func (w *Response) start(size int64, body []byte) error {
	if w.err != nil || w.sent || size < 0 || phrases[w.Code] == "" {
		return io.ErrUnexpectedEOF
	}
	b := make([]byte, 0, 512)
	b = append(b, "HTTP/1.1 "...)
	b = strconv.AppendInt(b, int64(w.Code), 10)
	b = append(b, ' ')
	b = append(b, phrases[w.Code]...)
	b = append(b, "\r\nDate: "...)
	b = time.Now().UTC().AppendFormat(b, "Mon, 02 Jan 2006 15:04:05 GMT")
	b = append(b, "\r\n"...)
	for k, values := range w.header {
		if k == "" || k != textproto.CanonicalMIMEHeaderKey(k) {
			return io.ErrUnexpectedEOF
		}
		for _, c := range k {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return io.ErrUnexpectedEOF
			}
		}
		switch k {
		case "Content-Length", "Connection", "Transfer-Encoding", "Trailer", "Upgrade", "Date":
			return io.ErrUnexpectedEOF
		}
		for _, v := range values {
			if len(k) > maxResponseHeader-len(b)-4 || len(v) > maxResponseHeader-len(b)-4-len(k) {
				return io.ErrShortWrite
			}
			for i := 0; i < len(v); i++ {
				if v[i] < 32 || v[i] == 127 {
					return io.ErrUnexpectedEOF
				}
			}
			b = append(b, k...)
			b = append(b, ": "...)
			b = append(b, v...)
			b = append(b, "\r\n"...)
		}
	}
	if w.close || tcp.Draining(w.server) {
		b = append(b, "Connection: close\r\n"...)
	}
	if w.Code != 204 && w.Code != 304 {
		b = append(b, "Content-Length: "...)
		b = strconv.AppendInt(b, size, 10)
		b = append(b, "\r\n"...)
	} else if size != 0 {
		return io.ErrUnexpectedEOF
	}
	b = append(b, "\r\n"...)
	if len(b) > maxResponseHeader {
		return io.ErrShortWrite
	}
	w.sent = true
	if w.head || len(body) == 0 {
		n, err := w.out.Write(b)
		if err == nil && n != len(b) {
			return io.ErrShortWrite
		}
		return err
	}
	parts := net.Buffers{b, body}
	n, err := parts.WriteTo(w.out)
	if err == nil && n != int64(len(b)+len(body)) {
		return io.ErrShortWrite
	}
	return err
}
func (w *Response) send() error {
	if w.sent {
		return w.err
	}
	body := w.Body.Bytes()
	if w.page != nil {
		if len(body) != 0 {
			w.err = io.ErrShortWrite
			return w.err
		}
		body = w.page
	}
	w.err = w.start(int64(len(body)), body)
	return w.err
}

// Stream writes exactly size bytes. A short transfer closes the socket.
func (w *Response) Stream(src io.Reader, size int64) (int64, error) {
	if w.out == nil {
		return io.CopyN(w, src, size)
	}
	if w.page != nil || w.Body.Len() != 0 || w.sent || w.Code != 200 {
		w.err = io.ErrUnexpectedEOF
		return 0, w.err
	}
	w.err = w.start(size, nil)
	if w.err == nil && !w.head {
		w.n, w.err = io.CopyN(w.out, src, size)
	}
	return w.n, w.err
}

func Error(w *Response, msg string, code int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintln(w, msg)
}
func Redirect(w *Response, to string, code int) {
	w.Header().Set("Location", to)
	w.WriteHeader(code)
}
