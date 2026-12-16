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
)

// Writers are valid only until ServeHTTP returns. Neither requests nor
// response headers belong to this pool.
var responsePool = sync.Pool{New: func() any { return new(response) }}

// Used only when the transport cannot read directly from the source.
var copyBuffers = sync.Pool{New: func() any { return new([32 << 10]byte) }}

func (w *response) release() {
	*w = response{}
	responsePool.Put(w)
}

type response struct {
	http.ResponseWriter
	meta     *requestMeta
	status   int
	bytes    int64
	hijacked bool
	http11   bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Commit through the recorder so status and byte counts reflect what
// the transport accepted. Later writes must not mutate committed headers.
func (w *response) WriteBuffered(status int, media respond.MediaType, body []byte) bool {
	if w.meta == nil || w.status != 0 || w.hijacked {
		return false
	}
	meta := w.meta
	w.meta = nil
	// At 8 KiB the default HTTP/1.1 writer needs another write to end
	// a chunked reply. Only frame a complete response on net/http.
	if len(body) >= 8<<10 && status == http.StatusOK && w.http11 && meta.info.Value(http.ServerContextKey) != nil {
		setBufferedLength(w.Header(), len(body))
	}
	meta.fields.Commit(w, status, string(media), body)
	return true
}

// Honor middleware framing, including a nil header that suppresses a
// default. A transforming writer must control the length of its own output.
func setBufferedLength(h http.Header, size int) {
	for name := range h {
		if strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, "Transfer-Encoding") ||
			strings.EqualFold(name, "Content-Encoding") || strings.EqualFold(name, "Content-Range") ||
			strings.EqualFold(name, "Trailer") || strings.HasPrefix(name, http.TrailerPrefix) ||
			strings.EqualFold(name, "Upgrade") {
			return
		}
	}
	h.Set("Content-Length", strconv.Itoa(size))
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
