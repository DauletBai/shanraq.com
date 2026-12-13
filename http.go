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
	if ct := r.Header.Get("Content-Type"); ct != "application/json" {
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

// JSON adapts a typed endpoint. A 204 response discards the returned value.
func JSON[T any](status int, fn func(*http.Request) (T, error)) http.HandlerFunc {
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
		b, err := json.Marshal(value)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		write(w, status, "application/json", b)
	}
}

// WriteError exposes explicit 4xx problems and logs unexpected failures server-side.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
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
		var buf bytes.Buffer
		if err == nil {
			err = t.ExecuteTemplate(&buf, name, data)
		}
		if err != nil {
			WriteError(w, r, err)
			return
		}
		write(w, 200, "text/html; charset=utf-8", buf.Bytes())
	}
}

func write(w http.ResponseWriter, status int, media string, body []byte) {
	// Use canonical keys directly on the response path. Each header owns its slice.
	h := w.Header()
	h["Content-Type"] = []string{media}
	h["X-Content-Type-Options"] = []string{"nosniff"}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
