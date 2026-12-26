// Package jethttp provides an HTTP/1.1 server for bounded JSON APIs and HTML pages
// behind a trusted proxy. One parser handles each connection for its entire lifetime.
// Bind to a private listener and terminate TLS before handing off traffic.
// The root shanraq.com package uses this engine directly.
package jethttp

import (
	"context"
	"net"
	"time"

	"shanraq.com/internal/jethttp/tcp"
)

// Claims is the verified subject, roles and effective permissions for one request.
type Claims = tcp.Claims

// CurrentClaims returns a copy of the claims supplied by ResolveBearer.
func CurrentClaims(ctx context.Context) (Claims, bool) { return tcp.CurrentClaims(ctx) }

// Permitted checks a permission against the subject resolved for this request.
func Permitted(ctx context.Context, subject, permission string) bool {
	return tcp.Permitted(ctx, subject, permission)
}

// Config controls a single listener. Set Host and exactly one of Authenticate,
// ResolveBearer and AllowAnonymous. Zero limits and durations select defaults.
type Config struct {
	// Host is the expected DNS-style host, optionally with a decimal port.
	Host string
	// Authenticate validates a Bearer token under the request deadline.
	// Return a nonempty subject and true to grant access. Never log the token.
	// The function must be concurrency safe and honor context cancellation.
	Authenticate func(context.Context, string) (string, bool)
	// ResolveBearer verifies the token under the request deadline. Return empty
	// claims for invalid credentials (401) or an error for a failed lookup (503).
	// Return immutable grants. Never retain or log the raw bearer token.
	ResolveBearer func(context.Context, string) (Claims, error)
	// AllowAnonymous rejects requests carrying credentials.
	AllowAnonymous bool
	// BrowserReads permits a fixed list of browser navigation hints on GET
	// and HEAD only. Cookies, Origin, forwarding and framing remain restricted.
	BrowserReads bool
	// Polling defers timers for short actions that check ctx.Err().
	Polling bool
	// BatchReads groups up to eight complete GET/HEAD requests already
	// received on one connection into a single write. Enable only for
	// independent, fast reads. A slow action can delay earlier replies.
	// The group shares the first reply's write deadline.
	BatchReads bool
	// MaxConnections defaults to 512. Excess sockets are closed.
	MaxConnections int
	// MaxInFlight bounds concurrent authentication and actions, defaults
	// to MaxConnections. Excess requests receive 503 and close.
	MaxInFlight int
	// MaxRequests limits responses per connection. Zero means unlimited.
	MaxRequests    int
	HeaderTimeout  time.Duration // 5s
	IdleTimeout    time.Duration // 15s between requests
	BodyTimeout    time.Duration // 5s to finish a body
	WriteTimeout   time.Duration // 5s per reply
	RequestTimeout time.Duration // 4s for authentication, middleware and action
}

// Input carries Method, ID, Subject, Query, UserAgent, Accept, AcceptLanguage
// and Body. Path and Param are read-only slices borrowed until the action
// returns. Use in.PathString() or in.ParamString() to keep individual
// values, or in.Clone() for independent data including Body and Query.
// Decode rejects unknown JSON fields.
type Input = tcp.Input

// Reply is a bounded response with Status and Body. The server assigns ID.
type Reply = tcp.Reply

// Action takes a fresh request context and an Input and returns a Reply.
type Action = tcp.Action

// Middleware wraps a single action at startup. First registered runs first.
type Middleware = tcp.Middleware

// Endpoint associates Method and Path with Handle. The last segment may
// be a parameter such as /books/{id}. GET also accepts HEAD.
type Endpoint = tcp.Endpoint

// Resource groups List, Create, Get, Replace, Patch and Delete actions.
// Routes expands populated actions at a collection path such as /books.
type Resource = tcp.Resource

// JSON encodes value or returns a generic 500 if encoding fails.
func JSON(status int, value any) Reply { return tcp.JSON(status, value) }

// RequestID returns the server-generated ID, or "" outside a request.
func RequestID(ctx context.Context) string { return tcp.RequestID(ctx) }

// Server owns one listener. Construct it with New.
type Server struct{ server *tcp.Server }

// New checks configuration and compiles all routes before serving.
func New(c Config, routes []Endpoint, middleware ...Middleware) (*Server, error) {
	s, err := tcp.NewBackend(tcp.Options(c), routes, middleware...)
	if err != nil {
		return nil, err
	}
	return &Server{server: s}, nil
}

// Serve takes ownership of ln and returns net.ErrClosed after a normal stop.
// Wait for Shutdown to finish before exiting the process.
func (s *Server) Serve(ln net.Listener) error { return s.server.Serve(ln) }

// Shutdown stops admission and waits for in-flight replies. At the context
// deadline it closes remaining sockets, signals cancellation and returns
// ctx.Err(). Actions must cooperate to stop their own work.
func (s *Server) Shutdown(ctx context.Context) error { return s.server.Shutdown(ctx) }

// Close cancels all active requests and closes sockets without draining.
func (s *Server) Close() error { return s.server.Close() }
