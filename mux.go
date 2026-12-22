package shanraq

import (
	"context"
	"net/http"
	"slices"

	"shanraq.com/internal/respond"
)

// Registrar is the part of a ServeMux used by Shanraq route packages.
type Registrar interface {
	Handle(string, http.Handler)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

// Mux records explicit patterns during startup. Its zero value is ready to
// use. Finish registration before reading Patterns or serving requests.
type Mux struct {
	http.ServeMux
	patterns []string
	lookups  respond.LookupIndex
	bounded  bool
}

func (m *Mux) Handle(pattern string, h http.Handler) {
	m.ServeMux.Handle(pattern, h)
	if route, ok := h.(*respond.Lookup); ok && route != nil && route.Pattern == pattern {
		m.lookups.Add(route)
		m.bounded = m.bounded || route.Bounded
	}
	m.patterns = append(m.patterns, pattern)
}

func (m *Mux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(pattern, h)
	m.patterns = append(m.patterns, pattern)
}

// Patterns returns a sorted snapshot. GET also serves HEAD as in net/http.
func (m *Mux) Patterns() []string {
	patterns := slices.Clone(m.patterns)
	slices.Sort(patterns)
	return patterns
}

// GetJSON registers a typed GET and HEAD lookup with a 200 JSON response.
// Use a clean literal path ("/" matches only the root) or one final
// wildcard such as "/items/{id}". The callback receives the request
// context and the decoded segment, or an empty string for a literal.
// The segment is safe to retain but can share storage with the full
// request target. For a long-lived cache, consider strings.Clone on insert.
// Use JSON directly for handlers that need the full request or another status.
func GetJSON[T any](m Registrar, path string, fn func(context.Context, string) (T, error)) {
	route := respond.NewLookup(path, fn, WriteError)
	m.Handle(route.Pattern, route)
}

// GetBoundedJSON registers a side-effect-free GetJSON route that can also
// use readhttp on loopback or an explicitly enabled PublicNativeHTTP
// listener. Bound downstream work and encoded responses (1 MiB maximum).
// A disconnect does not cancel a running native callback. TLS, wrapped
// routers and requests with credentials retain standard HTTP dispatch.
func GetBoundedJSON[T any](m Registrar, path string, fn func(context.Context, string) (T, error)) {
	route := respond.NewLookup(path, fn, WriteError)
	route.Bounded = true
	m.Handle(route.Pattern, route)
}
