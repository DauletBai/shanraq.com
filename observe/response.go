package observe

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"sync"
)

// Writers are valid only until ServeHTTP returns. Neither requests nor
// response headers belong to this pool.
var responsePool = sync.Pool{New: func() any { return new(response) }}

func (w *response) release() {
	*w = response{}
	responsePool.Put(w)
}

type response struct {
	http.ResponseWriter
	status   int
	bytes    int64
	hijacked bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }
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
	return io.Copy(struct{ io.Writer }{w}, r)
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
