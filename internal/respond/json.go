// Package respond buffers successful responses for the core and versioned APIs.
package respond

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"reflect"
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
	if status != http.StatusNoContent {
		if encode := generated[T](); encode != nil {
			return Encoded(status, fn, fail, encode)
		}
	}
	return standard(status, fn, fail)
}

func standard[T any](status int, fn func(*http.Request) (T, error), fail func(http.ResponseWriter, *http.Request, error)) http.HandlerFunc {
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
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err != nil {
			fail(w, r, err)
			return
		}
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		if fast != nil && cooldown.Load() == 0 {
			if fast.write(w, status, reflect.ValueOf(value)) {
				return
			}
			// Retry oversized or invalid records with the standard encoder.
			// It preserves detailed errors and avoids repeated buffer growth.
			cooldown.Store(smallResponses)
		}
		if direct {
			err = writeJSON(w, status, value, &cooldown)
		} else {
			result := value
			err = writeJSON(w, status, &result, &cooldown)
		}
		if err != nil {
			fail(w, r, err)
		}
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

type bufferedWriter interface {
	WriteBuffered(int, MediaType, []byte) bool
}

// Write commits a complete response with isolated headers.
func Write(w http.ResponseWriter, status int, media string, body []byte) {
	if bw, ok := w.(bufferedWriter); ok && bw.WriteBuffered(status, MediaType(media), body) {
		return
	}
	// One allocation per response. Limit capacity so appending to either
	// header cannot overwrite the other.
	h := w.Header()
	values := [2]string{media, "nosniff"}
	h["Content-Type"] = values[:1:1]
	h["X-Content-Type-Options"] = values[1:]
	w.WriteHeader(status)
	_, _ = w.Write(body[:len(body):len(body)])
}
