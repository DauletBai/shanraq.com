package readhttp

import (
	"bytes"
	"net"
	"net/http"
	"strconv"
	"time"

	"shanraq.com/internal/respond"
)

const bodyLimit = 1 << 20

// Freeze the headers when the handler commits. Frame the buffered body
// ourselves so a handler cannot leave a stale length on the connection.
type response struct {
	header               http.Header
	second               int64
	date                 []byte
	wire                 bytes.Buffer
	body                 []byte
	status               int
	failed, sniff, close bool
}

func (w *response) reset() {
	clear(w.header)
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
	_, typed := w.header["Content-Type"]
	w.sniff = !typed && w.header.Get("Content-Encoding") == ""
	if w.header.Write(&w.wire) != nil || w.wire.Len() > headerLimit {
		w.failed = true
	}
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
	if !head {
		w.wire.Write(w.body)
	}
	_, err := c.Write(w.wire.Bytes())
	if w.wire.Cap() > 64<<10 {
		w.wire = bytes.Buffer{}
	}
	if cap(w.body) > 64<<10 {
		w.body = nil
	}
	return err == nil && !w.close && !closeAfter
}
