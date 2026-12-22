package readhttp

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

const (
	bodyLimit       = 1 << 20
	retainedLimit   = 64 << 10
	smallLimit      = 4 << 10
	localBodyLimit  = 2 * smallLimit
	trimAfter       = 32
	vectorThreshold = 32 << 10
	frameLengthRoom = len("Content-Length: 32767\r\n\r\n")
	sniffLimit      = 512 // http.DetectContentType examines at most this many bytes.
)

// Freeze the headers when the handler commits. Frame the buffered body
// ourselves so a handler cannot leave a stale length on the connection.
type response struct {
	header                     http.Header
	policy                     webpolicy.BufferedHeaders
	second                     int64
	okPrefix                   []byte
	wire                       bytes.Buffer
	body                       []byte
	prefix                     []byte // reserved space immediately before body for a joined write
	parts                      net.Buffers
	cache                      *bodyCache
	status, length             int
	framed                     int // end of headers before an inline Content-Length and body
	smallRun                   uint8
	failed, sniff, close, head bool
}

// Release oversized buffers only after a sustained change in response size.
// Alternating payloads can still reuse the connection's storage.
func (w *response) trim() {
	if max(cap(w.body), w.wire.Cap()) <= localBodyLimit {
		w.smallRun = 0
		return
	}
	if max(w.length, w.wire.Len()) > smallLimit {
		// A medium frame can outlive a change to the sharing policy.
		if w.framed != 0 && (w.wire.Cap() > retainedLimit || w.cache != nil && w.cache.share(w.length)) {
			w.wire = bytes.Buffer{}
		}
		w.smallRun = 0
		return
	}
	w.smallRun++
	if w.smallRun < trimAfter {
		return
	}
	w.smallRun = 0
	if cap(w.body) > localBodyLimit {
		w.body = nil
	}
	if w.wire.Cap() > localBodyLimit {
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
	w.status, w.length, w.framed = 0, 0, 0
	w.policy = webpolicy.BufferedHeaders{}
	w.failed, w.sniff, w.close, w.head = false, false, false, false
	w.wire.Reset()
	w.body = w.body[:0]
	w.prefix = nil
}

func (w *response) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	if w.policy.RequestID != "" {
		w.policy.Materialize(w.header)
	}
	return w.header
}

// WriteBuffered takes the short path only before any middleware has set
// headers. The encoder owns body and may reuse its storage on return.
func (w *response) WriteBuffered(status int, media respond.MediaType, body []byte) bool {
	if w.status != 0 || w.policy.RequestID != "" || len(w.header) != 0 || !media.Direct() {
		return false
	}
	w.WriteHeader(status)
	w.sniff = false
	if media == "application/json" {
		w.wire.WriteString("Content-Type: application/json\r\nX-Content-Type-Options: nosniff\r\n")
	} else {
		w.wire.WriteString("Content-Type: text/html; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\n")
	}
	if !w.frame(body) {
		_, _ = w.Write(body)
	}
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
	const okLine = "HTTP/1.1 200 OK\r\n"
	// Leave room for the usual headers and a small JSON body on the
	// first response, before appending into AvailableBuffer.
	if w.wire.Cap() == 0 {
		if w.policy.Media != "" {
			// A monitored single write already knows its body size. Reserve
			// once on cold sockets, without growing for HEAD or shared bodies.
			size := 512
			if n := w.policy.BodySize; status == http.StatusOK && !w.head && n > 0 && n <= localBodyLimit {
				const fixed = len(okLine+"Date: "+http.TimeFormat+"\r\nContent-Type: \r\nX-Request-Id: \r\n") + frameLengthRoom
				size = max(size, fixed+len(w.policy.Block())+len(w.policy.Media)+len(w.policy.RequestID)+n)
			}
			w.wire.Grow(size)
		} else {
			w.wire.Grow(256)
		}
	}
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
	if w.policy.RequestID != "" {
		if w.policy.Media != "" {
			w.appendPolicy(w.policy.Block(), w.policy.Media, w.policy.RequestID)
			return
		}
		w.Header()
	}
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
	if len(media) != 1 || !respond.MediaType(media[0]).Direct() ||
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
	w.appendPolicy(block, media[0], id[0])
	return true
}

func (w *response) appendPolicy(block, media, id string) {
	b := append(w.wire.AvailableBuffer(), block...)
	b = append(b, "Content-Type: "...)
	b = append(b, media...)
	b = append(b, "\r\nX-Request-Id: "...)
	b = append(b, id...)
	w.wire.Write(append(b, "\r\n"...))
}

// A typed response normally arrives in one write. Copy it straight into
// the outgoing frame while the encoder still owns the source. Only send
// after the handler returns, when the connection state is known.
func (w *response) frame(p []byte) bool {
	if w.status != 200 || w.head || w.failed || w.length != 0 || len(p) == 0 || len(p) >= vectorThreshold {
		return false
	}
	// Shared bodies already carry space for the headers. Keep them out of
	// the connection buffer so they can return to the server-wide cache.
	if len(p) > localBodyLimit && w.cache != nil && w.cache.share(len(p)) {
		return false
	}
	w.framed, w.length = w.wire.Len(), len(p)
	if extra := frameLengthRoom + len(p); extra > w.wire.Available() {
		// A reused small frame may come from a previous connection or a
		// shorter reply. Avoid doubling it just to fit the first larger body.
		// Subsequent growth uses the usual geometric buffer policy.
		if size := w.wire.Len() + extra; w.wire.Cap() == 512 && size < 1024 {
			var next bytes.Buffer
			next.Grow(size)
			next.Write(w.wire.Bytes())
			w.wire = next
		} else {
			w.wire.Grow(extra)
		}
	}
	b := append(w.wire.AvailableBuffer(), "Content-Length: "...)
	b = strconv.AppendInt(b, int64(len(p)), 10)
	b = append(b, "\r\n\r\n"...)
	w.wire.Write(append(b, p...))
	return true
}

// A second write needs the ordinary framing path.
func (w *response) unframe() {
	w.body = append(w.body[:0], w.wire.Bytes()[w.wire.Len()-w.length:]...)
	w.wire.Truncate(w.framed)
	w.framed = 0
}

func (w *response) Write(p []byte) (int, error) {
	if w.policy.Media != "" && w.frame(p) {
		return len(p), nil
	}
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
	if w.framed != 0 {
		w.unframe()
	}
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
	// Keep the header and body in sync even if other connections close
	// between writes and the server switches back to local storage.
	if w.length > cap(w.body) && w.cache != nil && (w.prefix != nil || w.cache.share(w.length)) {
		w.growBody()
	}
	return n, nil
}

func (w *response) growBody() {
	// Growth may move the body. A prefix is valid only in the same array.
	w.prefix = nil
	if w.length >= vectorThreshold {
		if buf := w.cache.take(w.length); buf != nil {
			w.body = append(buf, w.body...)
		}
		return
	}
	// Leave room for Content-Type, Content-Length and Connection. If the
	// final headers need more space, send falls back to the ordinary join.
	room := w.wire.Len() + 128
	buf := w.cache.take(room + w.length)
	if buf == nil {
		size := min(vectorThreshold, max(w.length, 2*cap(w.body)))
		buf = make([]byte, 0, room+size)
	}
	w.prefix = buf[:room]
	w.body = append(buf[room:room], w.body...)
}

func (w *response) send(c io.Writer, closeAfter bool) bool {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.failed {
		c.Write([]byte("HTTP/1.1 500 Internal Server Error\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		return false
	}
	if w.framed != 0 {
		if !closeAfter && !w.close {
			n, err := c.Write(w.wire.Bytes())
			return err == nil && n == w.wire.Len()
		}
		w.sendClosingFrame(c)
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
	} else if w.prefix != nil && len(w.prefix) >= w.wire.Len() {
		// Only expose bytes filled by this response, even on a cache hit.
		packet := w.prefix[len(w.prefix)-w.wire.Len() : len(w.prefix)+len(w.body)]
		copy(packet, w.wire.Bytes())
		n, err := c.Write(packet)
		ok = err == nil && n == len(packet)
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
	// A prefixed packet always returns as a whole, even if the number of
	// connections dropped while the handler was writing.
	if w.cache != nil && (w.prefix != nil || w.cache.share(cap(w.body))) {
		// A response buffered before the policy changed may have left
		// a second, joined copy on this connection.
		if w.wire.Cap() > localBodyLimit {
			w.wire = bytes.Buffer{}
		}
		storage := w.body
		if w.prefix != nil {
			storage = w.prefix
		}
		w.prefix, w.body = nil, nil
		if ok {
			w.cache.put(storage)
		}
	} else if cap(w.body) > retainedLimit {
		w.body = nil
	}
	return ok && !w.close && !closeAfter
}

// Insert the close field before the blank line without unpacking the
// payload. The connection ends here, including on a short write.
func (w *response) sendClosingFrame(c io.Writer) {
	packet := w.wire.Bytes()
	packet = slices.Insert(packet, len(packet)-w.length-2, []byte("Connection: close\r\n")...)
	c.Write(packet)
}
