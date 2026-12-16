package readhttp

import (
	"bytes"
	"context"
	"net/http"

	"shanraq.com/internal/respond"
)

// PublicMux serves public JSON lookups that need only cancellation and
// one optional path value. Its zero value is ready for registration.
// Finish registration before serving. Wrap it like any other http.Handler
// when middleware is required. Only a directly mounted *PublicMux can
// skip constructing an http.Request on a matching keep-alive request.
type PublicMux struct {
	// BatchWrites allows up to eight small replies per write when the
	// proxy pipelines requests. Only enable for fast, independent lookups.
	// A slower lookup can delay earlier replies on the same connection.
	BatchWrites bool

	// OnError receives a full request on handler or encoding errors.
	// Set it to shanraq.WriteError for the framework's problem responses.
	// The default returns a generic 500 without exposing the error.
	OnError func(http.ResponseWriter, *http.Request, error)

	mux           http.ServeMux
	exact, prefix map[string]*publicRoute
}

type publicRoute = respond.Lookup

// GetJSON registers a GET and HEAD endpoint. Use a clean literal path
// such as /products or a single final wildcard such as /products/{id}.
// The callback receives an owned, decoded value, empty for literal routes.
// It must not rely on query parameters, headers or user identity.
func GetJSON[T any](m *PublicMux, pattern string, fn func(context.Context, string) (T, error)) {
	route := respond.NewLookup(pattern, fn, m.fail)
	m.mux.Handle(route.Pattern, route)
	if m.exact == nil {
		m.exact = make(map[string]*publicRoute)
		m.prefix = make(map[string]*publicRoute)
	}
	if route.Key == "" {
		m.exact[route.Literal] = route
	} else {
		m.prefix[route.Literal] = route
	}
}

func (m *PublicMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mux.ServeHTTP(w, r)
}

func (m *PublicMux) fail(w http.ResponseWriter, r *http.Request, err error) {
	if m.OnError != nil {
		m.OnError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.Write(w, 500, "application/json", []byte(`{"error":"internal_error"}`))
}

// Only match canonical, already scanned paths. Literal routes always win.
// The map probes borrow bytes. Only the parameter crosses into user code.
func (m *PublicMux) match(req requestMatch) (*publicRoute, string) {
	if req.pathEnd < 1 {
		return nil, ""
	}
	p := req.target[:req.pathEnd]
	if r := m.exact[string(p)]; r != nil {
		return r, ""
	}
	i := bytes.LastIndexByte(p, '/') + 1
	r := m.prefix[string(p[:i])]
	if r == nil || i == len(p) || string(p[i:]) == "." || string(p[i:]) == ".." {
		return nil, ""
	}
	return r, string(p[i:])
}

// Keep the input buffered until error handling is finished. A failure
// needs the original request metadata but must never rerun the handler.
func (m *PublicMux) dispatch(batch *requestScopes, w *response, route *publicRoute, value string, headers *headerBlock, match requestMatch, remote string) {
	ctx, cancel := batch.begin()
	defer batch.end(ctx, cancel)
	if err := route.Send(w, ctx, value); err != nil {
		r := headers.request(match)
		r.RemoteAddr, r.Pattern = remote, route.Pattern
		if route.Key != "" {
			r.SetPathValue(route.Key, value)
		}
		m.fail(w, r.WithContext(ctx), err)
	}
}
