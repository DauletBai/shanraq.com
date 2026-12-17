// Package webpolicy shares browser defaults between middleware, session
// guards, response caching and panic recovery.
package webpolicy

import (
	"context"
	"net/http"
	"strings"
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
// policy directly. It runs the same checks for every caller.
type Handler func(http.ResponseWriter, *http.Request, *Fields)

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h(w, r, new(Fields))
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

// Monitored is the exact outer monitor installed by the framework.
// Only a transport dispatching a fresh, exclusively owned request may
// supply the initial context. Wrappers may retain their input.
type Monitored func(w http.ResponseWriter, r *http.Request, initial context.Context)

func (h Monitored) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h(w, r, nil)
}
