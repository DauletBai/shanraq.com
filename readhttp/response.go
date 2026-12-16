package readhttp

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

const (
	bodyLimit       = 1 << 20
	retainedLimit   = 64 << 10
	smallLimit      = 4 << 10
	trimAfter       = 32
	vectorThreshold = 32 << 10
	sniffLimit      = 512 // http.DetectContentType examines at most this many bytes.
)

// Freeze the headers when the handler commits. Frame the buffered body
// ourselves so a handler cannot leave a stale length on the connection.
type response struct {
	header                     http.Header
	second                     int64
	okPrefix                   []byte
	wire                       bytes.Buffer
	body                       []byte
	parts                      net.Buffers
	cache                      *bodyCache
	status, length             int
	smallRun                   uint8
	failed, sniff, close, head bool
}

// Release oversized buffers only after a sustained change in response size.
// Alternating payloads can still reuse the connection's storage.
func (w *response) trim() {
	const keep = 2 * smallLimit
	if max(cap(w.body), w.wire.Cap()) <= keep || max(w.length, w.wire.Len()) > smallLimit {
		w.smallRun = 0
		return
	}
	w.smallRun++
	if w.smallRun < trimAfter {
		return
	}
	w.smallRun = 0
	if cap(w.body) > keep {
		w.body = nil
	}
	if w.wire.Cap() > keep {
		w.wire = bytes.Buffer{}
	}
}

func (w *response) reset() {
	w.trim()
	// A large map keeps its backing storage even after clear.
	if len(w.header) > 64 {
		w.header = make(http.Header)
	} else {
		clear(w.header)
	}
	w.status, w.length = 0, 0
	w.failed, w.sniff, w.close, w.head = false, false, false, false
	w.wire.Reset()
	w.body = w.body[:0]
}

func (w *response) Header() http.Header { return w.header }

// WriteBuffered takes the short path only before any middleware has set
// headers. The encoder owns body and may reuse its storage on return.
func (w *response) WriteBuffered(status int, media respond.MediaType, body []byte) bool {
	if w.status != 0 || len(w.header) != 0 || (media != "application/json" && media != "text/html; charset=utf-8") {
		return false
	}
	w.WriteHeader(status)
	w.sniff = false
	if media == "application/json" {
		w.wire.WriteString("Content-Type: application/json\r\nX-Content-Type-Options: nosniff\r\n")
	} else {
		w.wire.WriteString("Content-Type: text/html; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\n")
	}
	_, _ = w.Write(body)
	return true
}

func (w *response) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	if status < 200 || status > 599 {
		w.failed = true
		return
	}
	w.status = status
	// Leave room for the usual headers and a small JSON body on the
	// first response, before appending into AvailableBuffer.
	if w.wire.Cap() == 0 {
		w.wire.Grow(256)
	}
	const okLine = "HTTP/1.1 200 OK\r\n"
	_, customDate := w.header["Date"]
	b := w.wire.AvailableBuffer()
	if status != http.StatusOK || customDate {
		b = append(b, "HTTP/1.1 "...)
		b = strconv.AppendInt(b, int64(status), 10)
		b = append(b, ' ')
		b = append(b, http.StatusText(status)...)
		b = append(b, "\r\n"...)
	}
	if !customDate {
		now := time.Now()
		if now.Unix() != w.second || len(w.okPrefix) == 0 {
			w.second = now.Unix()
			if w.okPrefix == nil {
				w.okPrefix = make([]byte, 0, 64)
			}
			prefix := append(w.okPrefix[:0], okLine+"Date: "...)
			prefix = now.UTC().AppendFormat(prefix, http.TimeFormat)
			w.okPrefix = append(prefix, "\r\n"...)
		}
		prefix := w.okPrefix
		if status != http.StatusOK {
			prefix = prefix[len(okLine):]
		}
		b = append(b, prefix...)
	}
	w.wire.Write(b)
	if len(w.header) == 0 {
		w.sniff = true
		return
	}
	if w.writePolicyHeaders() {
		return
	}
	for key := range w.header {
		switch http.CanonicalHeaderKey(key) {
		case "Content-Length":
			delete(w.header, key)
		case "Connection":
			w.close = true
			delete(w.header, key)
		case "Transfer-Encoding", "Trailer", "Upgrade":
			w.failed = true
			return
		}
	}
	_, typed := w.header["Content-Type"]
	w.sniff = !typed && w.header.Get("Content-Encoding") == ""
	if w.header.Write(&w.wire) != nil || w.wire.Len() > headerLimit {
		w.failed = true
	}
}

// Only the exact production policy, typed response and fresh request ID
// qualify. Custom fields and values use Header.Write and its sanitization.
func (w *response) writePolicyHeaders() bool {
	h := w.header
	media, id := h["Content-Type"], h["X-Request-Id"]
	if len(media) != 1 || (media[0] != "application/json" && media[0] != "text/html; charset=utf-8") ||
		len(id) != 1 || len(id[0]) == 0 || len(id[0]) > 64 {
		return false
	}
	for i := 0; i < len(id[0]); i++ {
		c := id[0][i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	block := webpolicy.DefaultBlock(h, 2)
	if block == "" {
		return false
	}
	w.wire.WriteString(block)
	w.wire.WriteString("Content-Type: ")
	w.wire.WriteString(media[0])
	w.wire.WriteString("\r\nX-Request-Id: ")
	w.wire.WriteString(id[0])
	w.wire.WriteString("\r\n")
	return true
}

func (w *response) Write(p []byte) (int, error) {
	keep, err := w.prepare(len(p))
	if err != nil {
		return 0, err
	}
	w.body = append(w.body, p[:keep]...)
	return len(p), nil
}

// WriteString copies directly from the string into the owned body buffer.
func (w *response) WriteString(s string) (int, error) {
	keep, err := w.prepare(len(s))
	if err != nil {
		return 0, err
	}
	w.body = append(w.body, s[:keep]...)
	return len(s), nil
}

// Count the full representation even when HEAD only needs a sniffing prefix.
func (w *response) prepare(n int) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.status == 204 || w.status == 304 || w.status == 205 {
		return 0, http.ErrBodyNotAllowed
	}
	if n > bodyLimit-w.length {
		w.failed = true
		return 0, http.ErrContentLength
	}
	w.length += n
	if w.head {
		if !w.sniff {
			return 0, nil
		}
		return min(n, sniffLimit-len(w.body)), nil
	}
	if w.length > retainedLimit && w.length > cap(w.body) && w.cache != nil {
		if buf := w.cache.take(w.length); buf != nil {
			w.body = append(buf, w.body...)
		}
	}
	return n, nil
}

func (w *response) send(c io.Writer, closeAfter bool) bool {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.failed {
		c.Write([]byte("HTTP/1.1 500 Internal Server Error\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		return false
	}
	b := w.wire.AvailableBuffer()
	if w.sniff && len(w.body) > 0 {
		b = append(b, "Content-Type: "...)
		b = append(b, http.DetectContentType(w.body)...)
		b = append(b, "\r\n"...)
	}
	if w.status != 204 && w.status != 304 {
		b = append(b, "Content-Length: "...)
		b = strconv.AppendInt(b, int64(w.length), 10)
		b = append(b, "\r\n"...)
	}
	if closeAfter || w.close {
		b = append(b, "Connection: close\r\n"...)
	}
	b = append(b, "\r\n"...)
	w.wire.Write(b)
	var ok bool
	// Avoid splitting a medium response into two Write calls on wrappers
	// that cannot use the TCP vector path.
	_, tcp := c.(*net.TCPConn)
	if !w.head && (w.wire.Len()+len(w.body) > retainedLimit || tcp && len(w.body) >= vectorThreshold) {
		// TCP can write both slices together. Keep the descriptors across
		// requests, but drop both references even after a partial write.
		w.parts = append(w.parts[:0], w.wire.Bytes(), w.body)
		parts := w.parts
		want := w.wire.Len() + len(w.body)
		n, err := w.parts.WriteTo(c)
		clear(parts)
		w.parts = parts[:0]
		ok = err == nil && n == int64(want)
	} else {
		if !w.head {
			w.wire.Write(w.body)
		}
		n, err := c.Write(w.wire.Bytes())
		ok = err == nil && n == w.wire.Len()
	}
	if w.wire.Cap() > retainedLimit {
		w.wire = bytes.Buffer{}
	}
	if cap(w.body) > retainedLimit {
		if ok && w.cache != nil {
			w.cache.put(w.body)
		}
		w.body = nil
	}
	return ok && !w.close && !closeAfter
}
