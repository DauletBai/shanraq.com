// Package respond buffers successful responses for the core and versioned APIs.
package respond

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
)

// Keep responses private until rendering succeeds. Large responses can grow
// without a size limit, but their buffers do not stay in the pool.
const maxBufferCap = 64 << 10
const smallResponses = 2

var responseBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// Buffer borrows an empty buffer for one response.
func Buffer() *bytes.Buffer { return responseBuffers.Get().(*bytes.Buffer) }

// Release returns a small buffer to the pool.
func Release(buf *bytes.Buffer) {
	if buf.Cap() <= maxBufferCap {
		buf.Reset()
		responseBuffers.Put(buf)
	}
}

// JSON adapts a typed endpoint. A 204 response discards the returned value.
func JSON[T any](status int, fn func(*http.Request) (T, error), fail func(http.ResponseWriter, *http.Request, error)) http.HandlerFunc {
	return adapt(fn, fail, JSONWriter[T](status))
}

// JSONWriter selects an encoder once for both request and value handlers.
func JSONWriter[T any](status int) func(http.ResponseWriter, T) error {
	if status != http.StatusNoContent {
		// Match only the built-in string. Named types may define custom encoders.
		if encode, ok := any(encodeString).(func([]byte, T) ([]byte, error)); ok {
			return generatedWriter(status, encode)
		}
		if encode := generated[T](); encode != nil {
			return generatedWriter(status, encode)
		}
	}
	return standardWriter[T](status)
}

// Quote directly into the response scratch space. The two delimiters
// count towards the pool limit. Keep json/v2 errors for invalid UTF-8.
func encodeString(dst []byte, value string) ([]byte, error) {
	if len(value) <= maxBufferCap-2 {
		body, err := quoteField(slices.Grow(dst, len(value)+2), value)
		if err == nil {
			return body, nil
		}
	}
	return json.Marshal(value)
}

func adapt[T any](fn func(*http.Request) (T, error), fail func(http.ResponseWriter, *http.Request, error), write func(http.ResponseWriter, T) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err == nil {
			err = write(w, value)
		}
		if err != nil {
			fail(w, r, err)
		}
	}
}

func standardWriter[T any](status int) func(http.ResponseWriter, T) error {
	t := reflect.TypeFor[T]()
	var fast *plan
	if status != http.StatusNoContent {
		fast = recordPlan(t)
	}
	// Decide once at registration. The encoder needs addressable values,
	// but adding a second pointer costs an allocation for pointer results.
	kind := t.Kind()
	direct := kind == reflect.Pointer || kind == reflect.Interface
	// A size hint belongs to this endpoint only. Repeated large responses
	// are cheaper to marshal directly than to grow and discard a buffer.
	var cooldown atomic.Uint32
	return func(w http.ResponseWriter, value T) error {
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return nil
		}
		if fast != nil && cooldown.Load() == 0 {
			if fast.write(w, status, reflect.ValueOf(value)) {
				return nil
			}
			// Retry oversized or invalid records with the standard encoder.
			// It preserves detailed errors and avoids repeated buffer growth.
			cooldown.Store(smallResponses)
		}
		if direct {
			return writeJSON(w, status, value, &cooldown)
		}
		result := value
		return writeJSON(w, status, &result, &cooldown)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any, cooldown *atomic.Uint32) error {
	// Wait for two small responses before reusing buffers. Alternating
	// small and large results would otherwise discard a buffer every time.
	if remaining := cooldown.Load(); remaining != 0 {
		body, err := json.Marshal(value)
		if err != nil {
			return err
		}
		// Leave headroom for encoder growth when returning to the pool.
		if len(body) <= maxBufferCap/2 {
			cooldown.CompareAndSwap(remaining, remaining-1)
		} else if remaining != smallResponses {
			cooldown.Store(smallResponses)
		}
		Write(w, status, "application/json", body)
		return nil
	}
	buf := Buffer()
	defer Release(buf)
	if err := json.MarshalWrite(buf, value); err != nil {
		return err
	}
	if buf.Cap() > maxBufferCap {
		cooldown.Store(smallResponses)
	}
	Write(w, status, "application/json", buf.Bytes())
	return nil
}

// MediaType keeps the buffered response hook internal to Shanraq.
type MediaType string

// Direct lists the only media types that can be written as literal HTTP
// header values without going through the general header serializer.
func (m MediaType) Direct() bool {
	return m == "application/json" || m == "text/html; charset=utf-8"
}

type bufferedWriter interface {
	WriteBuffered(int, MediaType, []byte) bool
}

// Write commits a complete response with isolated headers.
func Write(w http.ResponseWriter, status int, media string, body []byte) {
	if bw, ok := w.(bufferedWriter); ok && bw.WriteBuffered(status, MediaType(media), body) {
		return
	}
	new(Fields).Commit(w, status, media, body, "")
}

// Fields backs a single buffered response. It must live as long as the
// header map and must never be pooled with a temporary response writer.
type Fields [2]string

func (values *Fields) Commit(w http.ResponseWriter, status int, media string, body []byte, length string) {
	h := w.Header()
	values[0] = media
	h["Content-Type"] = values[:1:1]
	if length == "" {
		values[1] = "nosniff"
		h["X-Content-Type-Options"] = values[1:]
	} else {
		// The browser policy normally owns nosniff already. Use the second
		// response slot for the length without growing every small response.
		values[1] = length
		h["Content-Length"] = values[1:]
		if v := h["X-Content-Type-Options"]; len(v) != 1 || cap(v) != 1 || v[0] != "nosniff" {
			h.Set("X-Content-Type-Options", "nosniff")
		}
	}
	w.WriteHeader(status)
	_, _ = w.Write(body[:len(body):len(body)])
}
