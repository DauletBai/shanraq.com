package tcp

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
)

// Input is valid during the call. Path and Param are borrowed and read-only.
// Use PathString or ParamString to keep one value, or Clone to retain an
// independent request. Body and ID are owned.
type Input struct {
	page        *pageScratch
	Method, ID  string
	NoCache     bool
	Param, Body []byte
	// Path is borrowed and read-only, just like Param. Query and selected
	// header values are owned. Subject comes from the authenticator.
	Path                                       []byte
	Query                                      url.Values
	Subject, UserAgent, Accept, AcceptLanguage string
}

// PathString returns the path without the query. The string can outlive the action.
func (in Input) PathString() string { return string(in.Path) }

// ParamString returns the final route parameter or "" for a literal route.
// The string can outlive the action.
func (in Input) ParamString() string { return string(in.Param) }

// Clone copies all mutable request data for use after the action returns.
// Call it before handing work to another goroutine. Immutable strings are
// shared. The clone has no connection buffer and HTMLBuffer returns nil.
// Cloning does not extend the lifetime of the request context.
func (in Input) Clone() Input {
	in.page = nil
	in.Path = bytes.Clone(in.Path)
	in.Param = bytes.Clone(in.Param)
	in.Body = bytes.Clone(in.Body)
	if in.Query != nil {
		q := make(url.Values, len(in.Query))
		for key, values := range in.Query {
			q[key] = slices.Clone(values)
		}
		in.Query = q
	}
	return in
}

// Action receives a fresh context canceled on return, timeout or shutdown.
// Return JSON, HTML for reads, or an empty 204. The server supplies the reply ID.
type Action func(context.Context, Input) Reply

// Middleware wraps an action once at registration. The first wrapper is
// outermost. Wrappers may pass a derived context to the next action.
type Middleware func(Action) Action

// Decode rejects unknown struct fields, duplicate names and trailing values.
func (in Input) Decode(dst any) error {
	return jsonv2.Unmarshal(in.Body, dst, jsonv2.RejectUnknownMembers(true))
}

// JSON builds an owned response. Encoding failures never expose a partial body.
func JSON(status int, value any) Reply {
	body, err := jsonv2.Marshal(value)
	if err != nil {
		return Reply{Status: 500, Body: []byte(`{"error":"internal_error"}`)}
	}
	return Reply{Status: status, Body: body}
}

type idKey struct{}

// Keep only immutable metadata on the request scope. The context may
// outlive dispatch, so it must never point back at the connection buffer.
type requestContext struct {
	context.Context
	id string
}

func (c *requestContext) Value(key any) any {
	if _, ok := key.(idKey); ok {
		return &c.id
	}
	return c.Context.Value(key)
}

// WithRequest derives a timed context. Always cancel it after dispatch.
func WithRequest(parent context.Context, id string, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	return &requestContext{ctx, id}, cancel
}

// RequestID lets downstream calls correlate work without retaining Input.
// A context outside this listener returns the empty string.
func RequestID(ctx context.Context) string {
	switch id := ctx.Value(idKey{}).(type) {
	case *groupedContext:
		return id.id()
	case *string:
		return *id
	}
	return ""
}

// Endpoint registers a literal path or a single final named segment.
type Endpoint struct {
	Method, Path string
	Handle       Action
}

var methods = [...]string{"GET", "POST", "PUT", "PATCH", "DELETE"}

type requestFactory func(context.Context, string, time.Duration) (context.Context, context.CancelFunc)

type api struct {
	request requestFactory
	host    string
	timeout time.Duration
	routers [len(methods)]*jethttp.Router[Action]
}

// NewAPI creates a separate experimental listener for local JSON APIs.
// GET also serves HEAD. No credentials or public access control are supported.
func NewAPI(host string, timeout time.Duration, endpoints []Endpoint, middleware ...Middleware) (*Server, error) {
	return newAPI(WithRequest, host, timeout, endpoints, middleware)
}

// NewPollingAPI opts a listener into deferred timers for synchronous
// actions checking Err. Prefer NewAPI when actions or middleware use
// Done, derive child contexts or frequently look up arbitrary values.
func NewPollingAPI(host string, timeout time.Duration, endpoints []Endpoint, middleware ...Middleware) (*Server, error) {
	return newAPI(WithPollingRequest, host, timeout, endpoints, middleware)
}

func newAPI(request requestFactory, host string, timeout time.Duration, endpoints []Endpoint, middleware []Middleware) (*Server, error) {
	if !jethttp.ValidHost(host) {
		return nil, errors.New("jethttp: invalid host")
	}
	return buildAPI(request, host, timeout, endpoints, middleware)
}

func buildAPI(request requestFactory, host string, timeout time.Duration, endpoints []Endpoint, middleware []Middleware) (*Server, error) {
	if timeout <= 0 || len(endpoints) == 0 {
		return nil, errors.New("jethttp: invalid host, timeout or empty API")
	}
	a := &api{request: request, host: host, timeout: timeout}
	var groups [len(methods)][]jethttp.Route[Action]
	for _, ep := range endpoints {
		i := methodIndex(ep.Method)
		if i < 0 || ep.Method == "HEAD" || ep.Handle == nil {
			return nil, errors.New("jethttp: invalid method or action")
		}
		for j := len(middleware) - 1; j >= 0; j-- {
			if middleware[j] == nil {
				return nil, errors.New("jethttp: nil middleware")
			}
			ep.Handle = middleware[j](ep.Handle)
			if ep.Handle == nil {
				return nil, errors.New("jethttp: middleware returned nil")
			}
		}
		groups[i] = append(groups[i], jethttp.Route[Action]{Pattern: ep.Path, Handler: ep.Handle})
	}
	for i, g := range groups {
		if len(g) == 0 {
			continue
		}
		r, ok := jethttp.Compile(g)
		if !ok {
			return nil, errors.New("jethttp: invalid or duplicate route")
		}
		a.routers[i] = r
	}
	return &Server{api: a, Policy: "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\n"}, nil
}

func methodIndex(m string) int {
	if m == "HEAD" {
		return 0
	}
	for i, name := range methods {
		if name == m {
			return i
		}
	}
	return -1
}

func (a *api) match(req jethttp.Request, method string) (Action, []byte, string) {
	index := methodIndex(method)
	if index >= 0 && a.routers[index] != nil {
		if h, v, ok := a.routers[index].MatchBytes(req); ok {
			return h, v, ""
		}
	}
	allow := ""
	for i, r := range a.routers {
		if i == index || r == nil {
			continue
		}
		if _, _, ok := r.MatchBytes(req); ok {
			if allow != "" {
				allow += ", "
			}
			allow += methods[i]
			if i == 0 {
				allow += ", HEAD"
			}
		}
	}
	return nil, nil, allow
}

// Read exactly the missing bytes, leaving any pipelined suffix in the
// connection buffer. Preserve a terminal error even when its accompanying
// bytes complete the body. A partial body must never reach dispatch.
func readBody(src io.Reader, buffered []byte, size int, readErr *error) ([]byte, int, bool) {
	if size == 0 {
		return nil, 0, true
	}
	if len(buffered) < size && *readErr != nil {
		return nil, 0, false
	}
	body := make([]byte, size)
	used := copy(body, buffered)
	for pos := used; pos < size; {
		n, err := src.Read(body[pos:])
		pos += n
		*readErr = err
		if n == 0 || (err != nil && pos < size) {
			return nil, 0, false
		}
	}
	return body, used, true
}

func validJSON(body []byte) bool {
	return len(body) <= jethttp.MaxBody && utf8.Valid(body) && json.Valid(body)
}

func (a *api) dispatch(parent context.Context, req jethttp.Request, method string, body []byte) (reply Reply, allow string) {
	return a.run(parent, req, method, body, nil, nil, &requestIDs{}, nil)
}

func (a *api) run(parent context.Context, req jethttp.Request, method string, body []byte, fields *jethttp.Fields, opts *Options, ids *requestIDs, page *pageScratch) (reply Reply, allow string) {
	id := ids.next()
	fail := func(status int, msg string) Reply {
		return Reply{Status: status, ID: id, Body: []byte(msg)}
	}
	if !req.Allows(a.host) {
		return fail(421, `{"error":"invalid_host"}`), ""
	}
	var ctx context.Context
	if ids.group != nil {
		scope := ids.scope(a.timeout)
		defer scope.finish()
		ctx = scope
	} else if opts != nil && opts.Polling {
		// Defer directly to keep the cancellation closure off the heap.
		scope := newPollingContext(parent, id, a.timeout)
		defer scope.finish()
		ctx = scope
	} else {
		var cancel context.CancelFunc
		ctx, cancel = a.request(parent, id, a.timeout)
		defer cancel()
	}
	defer func() {
		if recover() != nil {
			reply = fail(500, `{"error":"internal_error"}`)
		}
	}()
	in := Input{Method: method, ID: id, Body: body, Path: slices.Clip(req.Path)}
	if opts != nil {
		if opts.Authenticate != nil || opts.ResolveBearer != nil {
			token, ok := bearer(fields.Authorization)
			if !ok {
				return fail(401, `{"error":"unauthorized"}`), ""
			}
			if ctx.Err() != nil {
				return fail(503, `{"error":"unavailable"}`), ""
			}
			var claims Claims
			if opts.ResolveBearer != nil {
				var err error
				claims, err = opts.ResolveBearer(ctx, token)
				if err != nil {
					return fail(503, `{"error":"unavailable"}`), ""
				}
				in.Subject = claims.Subject
			} else {
				in.Subject, ok = opts.Authenticate(ctx, token)
			}
			if ctx.Err() != nil {
				return fail(503, `{"error":"unavailable"}`), ""
			}
			if !ok || strings.TrimSpace(in.Subject) == "" {
				return fail(401, `{"error":"unauthorized"}`), ""
			}
			if opts.ResolveBearer != nil {
				ctx = context.WithValue(ctx, claimsKey{}, claims)
			}
		} else if fields.Authorization != nil {
			return fail(400, `{"error":"unexpected_credentials"}`), ""
		}
		query, ok := parseQuery(fields.Query)
		if !ok {
			return fail(400, `{"error":"invalid_query"}`), ""
		}
		in.Query = query
		in.NoCache = fields.NoCache
		in.UserAgent = string(fields.Agent)
		in.Accept = string(fields.Accept)
		in.AcceptLanguage = string(fields.Language)
	}
	if len(body) > 0 && (len(body) > jethttp.MaxBody || !jsontext.Value(body).IsValid()) {
		return fail(400, `{"error":"invalid_json"}`), ""
	}
	h, param, allow := a.match(req, method)
	if h == nil {
		if allow != "" {
			return fail(405, `{"error":"method_not_allowed"}`), allow
		}
		return fail(404, `{"error":"not_found"}`), ""
	}
	in.Param = slices.Clip(param)
	// The previous reply has already been copied to the frame, including
	// inside a pipeline. No handler may retain Input after it returns.
	if page != nil && (method == "GET" || method == "HEAD") {
		if page.used.Load() {
			page.used.Store(false)
		}
		in.page = page
	}
	if ctx.Err() == nil {
		reply = h(ctx, in)
	}
	if ctx.Err() != nil {
		return fail(503, `{"error":"unavailable"}`), ""
	}
	reply.ID = id
	if reply.media != 0 {
		if reply.Status == 200 && (method == "GET" || method == "HEAD") && len(reply.Body) <= jethttp.MaxBody && (reply.media >= imagePNG || utf8.Valid(reply.Body)) {
			return reply, ""
		}
		return fail(500, `{"error":"internal_error"}`), ""
	}
	switch reply.Status {
	case 204:
		if len(reply.Body) == 0 {
			return reply, ""
		}
	case 200, 201, 400, 401, 403, 404, 409, 422, 429, 503:
		if validJSON(reply.Body) {
			return reply, ""
		}
	}
	return fail(500, `{"error":"internal_error"}`), ""
}
