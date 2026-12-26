// Package shanraq builds HTTP/1.1 applications on JetHTTP. Compile routes
// with New and run the returned server on a private TCP listener. Terminate
// TLS and normalize requests at a trusted proxy. There is no parser switch.
package shanraq

import (
	"context"
	template "shanraq.com/jettmpl/layout"

	"shanraq.com/jethttp"
	"shanraq.com/resource/store"
)

// These aliases share the engine's request, response and server types.
// Applications can combine framework and engine routes without conversion.
type (
	Config     = jethttp.Config
	Server     = jethttp.Server
	Endpoint   = jethttp.Endpoint
	Input      = jethttp.Input
	Reply      = jethttp.Reply
	Action     = jethttp.Action
	Middleware = jethttp.Middleware
	Resource   = jethttp.Resource
)

// New compiles routes and middleware before accepting connections.
func New(c Config, routes []Endpoint, middleware ...Middleware) (*Server, error) {
	return jethttp.New(c, routes, middleware...)
}

// JSON encodes value as a bounded JSON response.
func JSON(status int, value any) Reply { return jethttp.JSON(status, value) }

// HTML escapes template data and discards partial output on failure.
func HTML(t *template.Template, data any) Reply { return jethttp.HTML(t, data) }

// RequestID returns the current JetHTTP request ID.
func RequestID(ctx context.Context) string { return jethttp.RequestID(ctx) }

// CRUD binds validated input and a store to native resource actions.
func CRUD[T, I any](db store.Store[T, I], decode func(Input) (I, Reply)) Resource {
	return jethttp.CRUD(db, decode)
}

// Problem builds a JetHTTP error with an optional field map.
func Problem(status int, code string, fields map[string]string) Reply {
	return jethttp.Problem(status, code, fields)
}
