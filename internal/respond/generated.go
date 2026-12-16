package respond

import (
	"encoding"
	"encoding/json/v2"
	"net/http"
)

// Encoder appends one complete value. Only the handler owns the destination.
type Encoder[T any] func([]byte, T) ([]byte, error)

// The exact T prevents an embedded model's promoted method from silently
// omitting fields of its enclosing type. Discovery runs at registration only.
func generated[T any]() Encoder[T] {
	var zero T
	provider, ok := any(zero).(interface {
		ShanraqJSONEncoder() func([]byte, T) ([]byte, error)
	})
	if !ok {
		return nil
	}
	// Keep application-defined JSON and text representations authoritative.
	switch any(&zero).(type) {
	case json.MarshalerTo, json.Marshaler, encoding.TextAppender, encoding.TextMarshaler:
		return nil
	}
	return provider.ShanraqJSONEncoder()
}

// ListEncoder returns nil for ordinary application types.
func ListEncoder[T any]() Encoder[[]T] {
	item := generated[T]()
	if item == nil {
		return nil
	}
	return func(dst []byte, rows []T) ([]byte, error) {
		dst = append(dst, '[')
		for i := range rows {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			dst, err = item(dst, rows[i])
			if err != nil {
				return nil, err
			}
		}
		return append(dst, ']'), nil
	}
}

// Encoded keeps an entire response private, including collection delimiters
// and pagination metadata, until the last string passes UTF-8 validation.
func Encoded[T any](status int, fn func(*http.Request) (T, error), fail func(http.ResponseWriter, *http.Request, error), encode Encoder[T]) http.HandlerFunc {
	if encode == nil || status == http.StatusNoContent {
		return adapt(fn, fail, standardWriter[T](status))
	}
	return adapt(fn, fail, generatedWriter(status, encode))
}

func generatedWriter[T any](status int, encode Encoder[T]) func(http.ResponseWriter, T) error {
	return func(w http.ResponseWriter, value T) error {
		buf := scratch.Get().(*[]byte)
		body, err := encode(*buf, value)
		if err != nil {
			scratch.Put(buf)
			return err
		}
		Write(w, status, "application/json", body)
		if cap(body) <= maxBufferCap {
			*buf = body[:0]
		}
		scratch.Put(buf)
		return nil
	}
}
