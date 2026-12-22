package observe

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

// Writers are valid only until ServeHTTP returns. Neither requests nor
// response headers belong to this pool.
var responsePool = sync.Pool{New: func() any { return new(response) }}

// Used only when the transport cannot read directly from the source.
var copyBuffers = sync.Pool{New: func() any { return new([32 << 10]byte) }}

func (w *response) reset() {
	// Retain only the decimal length and unissued random IDs. Both are
	// immutable and independent of request, writer and application data.
	*w = response{lastSize: w.lastSize, lastLength: w.lastLength, batch: w.batch, unusedIDs: w.unusedIDs}
}

func (w *response) release() {
	w.reset()
	responsePool.Put(w)
}

type response struct {
	http.ResponseWriter
	meta       *requestMeta
	policy     *webpolicy.BufferedHeaders
	status     int
	bytes      int64
	lastSize   int
	lastLength string
	batch      idReserve
	unusedIDs  string
	hijacked   bool
	http11     bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Commit through the recorder so status and byte counts reflect what
// the transport accepted. Later writes must not mutate committed headers.
func (w *response) WriteBuffered(status int, media respond.MediaType, body []byte) bool {
	if w.status != 0 || w.hijacked {
		return false
	}
	if p := w.policy; p != nil && p.RequestID != "" && media.Direct() {
		p.Media = string(media)
		p.BodySize = len(body)
		w.WriteHeader(status)
		_, _ = w.Write(body[:len(body):len(body)])
		return true
	}
	if w.meta == nil {
		return false
	}
	meta := w.meta
	w.meta = nil
	// At 8 KiB a chunked HTTP/1.1 reply needs a final write. Limit this
	// to complete OK, Created and Accepted responses on net/http.
	var length string
	if len(body) >= 8<<10 && status >= http.StatusOK && status <= http.StatusAccepted &&
		w.http11 && meta.info.Value(http.ServerContextKey) != nil && canSetLength(w.Header()) {
		if w.lastSize != len(body) {
			w.lastSize, w.lastLength = len(body), strconv.Itoa(len(body))
		}
		length = w.lastLength
	}
	meta.fields.Commit(w, status, string(media), body, length)
	return true
}

// Honor middleware framing, including a nil header that suppresses a
// default. A transforming writer must control the length of its own output.
func canSetLength(h http.Header) bool {
	for name := range h {
		if strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, "Transfer-Encoding") ||
			strings.EqualFold(name, "Content-Encoding") || strings.EqualFold(name, "Content-Range") ||
			strings.EqualFold(name, "Trailer") || strings.HasPrefix(name, http.TrailerPrefix) ||
			strings.EqualFold(name, "Upgrade") {
			return false
		}
	}
	return true
}

func (w *response) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	if w.status == 0 && (code >= 200 || code == 101) {
		w.status = code
	}
}
func (w *response) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

// Forward io.StringWriter without losing response accounting.
func (w *response) WriteString(s string) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.WriteString(w.ResponseWriter, s)
	w.bytes += int64(n)
	return n, err
}

// Preserve the server's optimized file transfer path.
func (w *response) ReadFrom(r io.Reader) (int64, error) {
	if fast, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err := fast.ReadFrom(r)
		if w.status == 0 && n > 0 {
			w.status = 200
		}
		w.bytes += n
		return n, err
	}
	// Hide ReaderFrom to avoid re-entering this method. Keep small bounded
	// copies cheap and never expose a previous response to the next reader.
	dst := struct{ io.Writer }{w}
	if limited, ok := r.(*io.LimitedReader); ok && limited.N <= 1024 {
		return io.Copy(dst, r)
	}
	buf := copyBuffers.Get().(*[32 << 10]byte)
	defer func() {
		clear(buf[:])
		copyBuffers.Put(buf)
	}()
	return io.CopyBuffer(dst, r, buf[:])
}

func (w *response) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err == nil && w.status == 0 {
		w.status = 200
	}
	return err
}

type flushWriter struct{ *response }

func (w flushWriter) Flush() { _ = w.FlushError() }

type hijackWriter struct{ *response }

func (w hijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	w.hijacked = err == nil
	return conn, rw, err
}

type streamWriter struct{ flushWriter }

func (w streamWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return hijackWriter{w.response}.Hijack()
}

// Direct type assertions by streaming handlers should reflect server support.
func (w *response) writer() http.ResponseWriter {
	_, flush := w.ResponseWriter.(http.Flusher)
	_, hijack := w.ResponseWriter.(http.Hijacker)
	switch {
	case flush && hijack:
		return streamWriter{flushWriter{w}}
	case flush:
		return flushWriter{w}
	case hijack:
		return hijackWriter{w}
	default:
		return w
	}
}
