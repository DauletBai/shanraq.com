// Package shanraq provides composable adapters for net/http applications.
package shanraq

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"

	"shanraq.com/observe"
)

// Chain applies middleware in request order. The first wraps all the others.
func Chain(h http.Handler, middleware ...func(http.Handler) http.Handler) http.Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		h = middleware[i](h)
	}
	return h
}

// Problem contains only information suitable for a public API response.
type Problem struct {
	Status int               `json:"-"`
	Code   string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func (p *Problem) Error() string { return p.Code }

// Decode reads exactly one non-null JSON value with a byte limit.
// Unknown struct fields and trailing data are rejected.
func Decode[T any](r *http.Request, limit int64) (T, error) {
	var zero T
	types := r.Header.Values("Content-Type")
	if len(types) != 1 {
		return zero, &Problem{Status: 415, Code: "expected_json"}
	}
	if ct := types[0]; ct != "application/json" {
		media, _, err := mime.ParseMediaType(ct)
		if err != nil || media != "application/json" {
			return zero, &Problem{Status: 415, Code: "expected_json"}
		}
	}
	if limit <= 0 {
		return zero, errors.New("shanraq: body limit must be positive")
	}
	if r.Body == nil {
		return zero, &Problem{Status: 400, Code: "invalid_json"}
	}
	body := http.MaxBytesReader(nil, r.Body, limit)
	var value *T
	if json.UnmarshalRead(body, &value, json.RejectUnknownMembers(true)) != nil || value == nil {
		// An early syntax error can precede a size or transport error.
		// Finish the bounded read to keep those errors authoritative.
		_, err := io.Copy(io.Discard, body)
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return zero, &Problem{Status: 413, Code: "body_too_large"}
		}
		if err != nil {
			return zero, &Problem{Status: 400, Code: "unreadable_body"}
		}
		return zero, &Problem{Status: 400, Code: "invalid_json"}
	}
	return *value, nil
}

// Keep responses private until rendering succeeds. Large responses can grow
// without a size limit, but their buffers do not stay in the pool.
const maxBufferCap = 64 << 10

var responseBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func releaseBuffer(buf *bytes.Buffer) {
	if buf.Cap() <= maxBufferCap {
		buf.Reset()
		responseBuffers.Put(buf)
	}
}

// JSON adapts a typed endpoint. A 204 response discards the returned value.
func JSON[T any](status int, fn func(*http.Request) (T, error)) http.HandlerFunc {
	// Decide once at registration. The encoder needs addressable values,
	// but adding a second pointer costs an allocation for pointer results.
	kind := reflect.TypeFor[T]().Kind()
	direct := kind == reflect.Pointer || kind == reflect.Interface
	// A size hint belongs to this endpoint only. Repeated large responses
	// are cheaper to marshal directly than to grow and discard a buffer.
	var cooldown atomic.Uint32
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		if direct {
			err = writeJSON(w, status, value, &cooldown)
		} else {
			result := value
			err = writeJSON(w, status, &result, &cooldown)
		}
		if err != nil {
			WriteError(w, r, err)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, value any, cooldown *atomic.Uint32) error {
	// Wait for two small responses before reusing buffers. Alternating
	// small and large results would otherwise discard a buffer every time.
	const smallResponses = 2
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
		write(w, status, "application/json", body)
		return nil
	}
	buf := responseBuffers.Get().(*bytes.Buffer)
	defer releaseBuffer(buf)
	if err := json.MarshalWrite(buf, value); err != nil {
		return err
	}
	if buf.Cap() > maxBufferCap {
		cooldown.Store(smallResponses)
	}
	write(w, status, "application/json", buf.Bytes())
	return nil
}

// WriteError exposes explicit 4xx problems and logs unexpected failures server-side.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := errors.AsType[*Problem](err)
	if !ok || p == nil || p.Status < 400 || p.Status >= 500 {
		observe.Logger(r.Context()).ErrorContext(r.Context(), "request failed", "route", r.Pattern, "error", err)
		p = &Problem{Status: 500, Code: "internal_error"}
	}
	b, err := json.Marshal(problemResponse(w, r, p))
	if err != nil {
		write(w, 500, "application/json", []byte(`{"error":"internal_error"}`))
		return
	}
	write(w, p.Status, "application/json", b)
}

// HTML executes a pre-parsed template before committing the response.
func HTML[T any](t *template.Template, name string, fn func(*http.Request) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fn(r)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		buf := responseBuffers.Get().(*bytes.Buffer)
		defer releaseBuffer(buf)
		if err := t.ExecuteTemplate(buf, name, data); err != nil {
			WriteError(w, r, err)
			return
		}
		write(w, 200, "text/html; charset=utf-8", buf.Bytes())
	}
}

func write(w http.ResponseWriter, status int, media string, body []byte) {
	// One allocation per response. Limit capacity so appending to either
	// header cannot overwrite the other.
	h := w.Header()
	values := [2]string{media, "nosniff"}
	h["Content-Type"] = values[:1:1]
	h["X-Content-Type-Options"] = values[1:]
	w.WriteHeader(status)
	_, _ = w.Write(body[:len(body):len(body)])
}
