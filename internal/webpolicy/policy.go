// Package webpolicy shares browser defaults between middleware, session
// guards, response caching and panic recovery.
package webpolicy

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"shanraq.com/internal/respond"
)

const CSP = "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'"

var defaults = [...]struct{ key, value string }{
	{"Content-Security-Policy", CSP},
	{"X-Frame-Options", "DENY"},
	{"X-Content-Type-Options", "nosniff"},
	{"Referrer-Policy", "no-referrer"},
	{"Permissions-Policy", "camera=(), microphone=(), geolocation=()"},
	{"Cross-Origin-Resource-Policy", "same-origin"},
}

// Handler accepts response-owned storage when the monitor wraps the
// policy directly. Nil fields mean the transport already holds the defaults.
// Return the next handler only after all checks pass.
// The request is transport-owned during these checks. Do not modify it,
// retain it or pass it to application code.
type Handler func(http.ResponseWriter, *http.Request, *Fields) http.Handler

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if next := h(w, r, new(Fields)); next != nil {
		next.ServeHTTP(w, r)
	}
}

type Fields [len(defaults)]string

func Apply(h http.Header) { new(Fields).Apply(h) }

// Apply preserves explicit upstream policies. Slices belong to this response.
func (values *Fields) Apply(h http.Header) {
	fresh := len(h) == 0 || len(h) == 1 && len(h["X-Request-Id"]) != 0
	for i, field := range defaults {
		if !fresh {
			if current := h[field.key]; len(current) != 0 && current[0] != "" {
				continue
			}
		}
		values[i] = field.value
		h[field.key] = values[i : i+1 : i+1]
	}
}

// Default allows the cache to recognize fixed, request-independent headers.
func Default(key string, values []string) bool {
	for _, field := range defaults {
		if key == field.key {
			return len(values) == 1 && values[0] == field.value
		}
	}
	return false
}

var origin http.CrossOriginProtection

// Allowed applies net/http's browser checks and rejects ambiguous metadata.
func Allowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	for _, key := range []string{"Origin", "Sec-Fetch-Site"} {
		values := r.Header.Values(key)
		if len(values) > 1 || len(values) == 1 && values[0] == "" {
			return false
		}
	}
	return origin.Check(r) == nil
}

// Build fixed response bytes once from the same fields Apply installs.
var defaultBlock = func() string {
	var b strings.Builder
	h := make(http.Header)
	Apply(h)
	if err := h.Write(&b); err != nil {
		panic(err)
	}
	return b.String()
}()

// BufferedHeaders belongs to one response on a trusted transport. An empty
// RequestID means that the ordinary header map is authoritative.
type BufferedHeaders struct {
	RequestID string
	Media     string
	BodySize  int // Allocation hint only. Never used as a wire length.
}

// Materialize hands mutable, response-owned fields to a handler. The map
// can then be edited freely, including deleting defaults.
func (p *BufferedHeaders) Materialize(h http.Header) {
	values := new(struct {
		Fields
		id, media [1]string
	})
	values.Apply(h)
	values.id[0] = p.RequestID
	h["X-Request-Id"] = values.id[:]
	if p.Media != "" {
		values.media[0] = p.Media
		h["Content-Type"] = values.media[:]
	}
	*p = BufferedHeaders{}
}

// Block is the immutable HTTP/1.1 representation of the default policy.
func (BufferedHeaders) Block() string { return defaultBlock }

// DefaultBlock returns the HTTP/1.1 fields only if all defaults are intact
// and the caller has accounted for every additional header.
func DefaultBlock(h http.Header, extra int) string {
	if len(h) != len(defaults)+extra {
		return ""
	}
	for _, field := range defaults {
		if v := h[field.key]; len(v) != 1 || v[0] != field.value {
			return ""
		}
	}
	return defaultBlock
}

// Identity holds immutable metadata for a single request. A context
// can outlive dispatch, so the slot is never returned to a pool.
type Identity struct {
	ID     string
	Logger *slog.Logger
}
type IdentityKey struct{}

// TransportRequest is valid only during one synchronous call from a transport
// that owns the request. Reuse requires proof that user code never saw the
// request or its mutable fields. Only the context may escape.
type TransportRequest struct {
	// Stream is private to the monitor. Only the serial owner of the
	// connection can pass it on to the next synchronous call.
	Stream   any
	Context  context.Context
	Reusable bool
	Headers  *BufferedHeaders
	// The native transport checks precedence before committing to a route.
	// Valid only for this request on this exact router.
	Match    respond.LookupMatch
	Identity *Identity // optional single-use slot owned by Context
}

// Monitored is the exact outer monitor installed by the framework.
type Monitored func(w http.ResponseWriter, r *http.Request, initial *TransportRequest)

func (h Monitored) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h(w, r, nil)
}
