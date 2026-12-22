// Package shanraq is a Go web framework with typed JSON handlers, HTML
// rendering and HTTP server lifecycle helpers.
//
// For native HTTP/1.1 JSON CRUD, use the separate [shanraq.com/jethttp]
// preview on main. Build routes with jethttp.Resource and start the
// listener with jethttp.New and Serve. See the [book API].
//
// Register a [JSON] handler on an existing [http.ServeMux]. Use [Decode]
// for strict JSON input and return a [Problem] for an explicit client error.
// The shnrq command is optional.
//
// # Standard Go handlers and ReadHTTP
//
// [Run] and [RunWithMonitor] accept a [Mux] with ordinary handlers and
// [GetBoundedJSON] lookups. Shanraq’s [shanraq.com/readhttp.Server] handles
// eligible GET and HEAD requests at any load. Use a numeric loopback address
// and an explicit host allowlist behind a trusted proxy. RC4 also offers
// experimental HTTP_PUBLIC_NATIVE=1 for a separate backend interface.
//
// A request outside the contract transfers the connection to [http.Server]
// before dispatch. The connection stays there until close. [RunTLS] uses
// Go’s standard server. See the [HTTP engine guide] for limits and examples.
//
// # E-commerce starter
//
// Generate a [Tea House] storefront with a PostgreSQL catalog, account roles,
// product variants, promotions, loyalty points and sales reports. Display
// currencies use fixed sample rates. Demo orders are recorded in USD.
//
//	go install shanraq.com/cmd/shnrq@v0.1.0-rc.4
//	shnrq new tea-house --template ecommerce
//	cd tea-house
//	bash demo.sh
//
// Use Go 1.27.5+, Bash and PostgreSQL tools. The script prints temporary
// administrator credentials and removes the demo database when stopped.
//
// [book API]: https://github.com/DauletBai/shanraq.com/tree/main/examples/jethttp
// [HTTP engine guide]: https://shanraq.com/docs#http-engine
// [Tea House]: https://shanraq.com/examples/shop
package shanraq

import (
	"encoding/json/v2"
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"

	"shanraq.com/internal/respond"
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

// JSON adapts a typed endpoint. A 204 response discards the returned value.
func JSON[T any](status int, fn func(*http.Request) (T, error)) http.HandlerFunc {
	return respond.JSON(status, fn, WriteError)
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
		respond.Write(w, 500, "application/json", []byte(`{"error":"internal_error"}`))
		return
	}
	respond.Write(w, p.Status, "application/json", b)
}

// HTML executes a pre-parsed template before committing the response.
func HTML[T any](t *template.Template, name string, fn func(*http.Request) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fn(r)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		buf := respond.Buffer()
		defer respond.Release(buf)
		if err := t.ExecuteTemplate(buf, name, data); err != nil {
			WriteError(w, r, err)
			return
		}
		respond.Write(w, 200, "text/html; charset=utf-8", buf.Bytes())
	}
}
