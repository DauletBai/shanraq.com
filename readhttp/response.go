package readhttp

import (
	"bytes"
	"net"
	"net/http"
	"strconv"
	"time"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

const (
	bodyLimit     = 1 << 20
	retainedLimit = 64 << 10
)

// Freeze the headers when the handler commits. Frame the buffered body
// ourselves so a handler cannot leave a stale length on the connection.
type response struct {
	header               http.Header
	second               int64
	date                 []byte
	wire                 bytes.Buffer
	body                 []byte
	parts                net.Buffers
	cache                *bodyCache
	status               int
	failed, sniff, close bool
}

func (w *response) reset() {
	// A large map keeps its backing storage even after clear.
	if len(w.header) > 64 {
		w.header = make(http.Header)
	} else {
		clear(w.header)
	}
	w.status = 0
	w.failed, w.sniff, w.close = false, false, false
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
	w.wire.WriteString("Content-Type: ")
	w.wire.WriteString(string(media))
	w.wire.WriteString("\r\nX-Content-Type-Options: nosniff\r\n")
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
	b := w.wire.AvailableBuffer()
	b = append(b, "HTTP/1.1 "...)
	b = strconv.AppendInt(b, int64(status), 10)
	b = append(b, ' ')
	b = append(b, http.StatusText(status)...)
	b = append(b, "\r\n"...)
	if _, ok := w.header["Date"]; !ok {
		now := time.Now()
		if now.Unix() != w.second || len(w.date) == 0 {
			w.second = now.Unix()
			w.date = now.UTC().AppendFormat(w.date[:0], http.TimeFormat)
		}
		b = append(b, "Date: "...)
		b = append(b, w.date...)
		b = append(b, "\r\n"...)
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
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.status == 204 || w.status == 304 || w.status == 205 {
		return 0, http.ErrBodyNotAllowed
	}
	if len(p) > bodyLimit-len(w.body) {
		w.failed = true
		return 0, http.ErrContentLength
	}
	if size := len(w.body) + len(p); size > retainedLimit && size > cap(w.body) && w.cache != nil {
		if buf := w.cache.take(size); buf != nil {
			w.body = append(buf, w.body...)
		}
	}
	w.body = append(w.body, p...)
	return len(p), nil
}

func (w *response) send(c net.Conn, head, closeAfter bool) bool {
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
		b = strconv.AppendInt(b, int64(len(w.body)), 10)
		b = append(b, "\r\n"...)
	}
	if closeAfter || w.close {
		b = append(b, "Connection: close\r\n"...)
	}
	b = append(b, "\r\n"...)
	w.wire.Write(b)
	var ok bool
	if !head && w.wire.Len()+len(w.body) > retainedLimit {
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
		if !head {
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
