// Package web provides JetHTTP browser routes for private HTTP/1.1 listeners
// behind a trusted reverse proxy. Bodies require a fixed length. The ordinary
// JSON listener does not enable cookies, forms or file transfers.
package web

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/textproto"
	"net/url"
	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
	"slices"
	"strings"
	"time"
)

type Request = tcp.WebRequest
type Handler func(*Response, *Request)
type Server = tcp.Server

func New(hosts []string, maxBody int, handle Handler) (*Server, error) {
	return NewWithOptions(Options{Hosts: hosts, MaxBody: maxBody}, handle)
}

// Options bounds a browser listener. RequestTimeout covers handler execution
// and writing the response. Zero keeps the default 30 seconds. Use a dedicated
// loopback listener for long operations such as local builds.
type Options struct {
	Hosts          []string
	MaxBody        int
	MaxConnections int
	RequestTimeout time.Duration
}

// NewWithOptions validates listener limits before serving.
func NewWithOptions(o Options, handle Handler) (*Server, error) {
	if handle == nil {
		return nil, errors.New("jethttp: missing website handler")
	}
	var server *Server
	dispatch := func(out io.Writer, r *Request, close bool) error {
		w := NewResponse(r.ID)
		w.out = out
		w.server = server
		w.head = r.Method == "HEAD"
		w.close = close
		handle(w, r)
		return w.send()
	}
	var err error
	server, err = tcp.NewWebsite(tcp.WebOptions{
		Hosts: o.Hosts, MaxBody: o.MaxBody, MaxConnections: o.MaxConnections,
		RequestTimeout: o.RequestTimeout, Dispatch: dispatch,
	})
	return server, err
}

// RequestForTest builds a detached request for action-level tests.
func RequestForTest(ctx context.Context, method string, u *url.URL, body []byte) *Request {
	r := tcp.NewWebRequest(ctx)
	r.ID = rand.Text()
	r.URL = u
	r.Host = u.Host
	r.Method = method
	r.Body = body
	r.Header = make(textproto.MIMEHeader)
	return r
}

type Routes struct {
	groups  map[string][]jethttp.Route[Handler]
	Missing Handler
}

func (m *Routes) Handle(pattern string, h Handler) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || h == nil || !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, method) {
		panic("jethttp: invalid route " + pattern)
	}
	if m.groups == nil {
		m.groups = make(map[string][]jethttp.Route[Handler])
	}
	m.groups[method] = append(m.groups[method], jethttp.Route[Handler]{Pattern: path, Handler: h})
}

func (m *Routes) Patterns() []string {
	var out []string
	for method, routes := range m.groups {
		for _, r := range routes {
			out = append(out, method+" "+r.Pattern)
		}
	}
	slices.Sort(out)
	return out
}

// Compile freezes the routes. Invalid patterns are configuration errors.
func (m *Routes) Compile() Handler {
	table := make(map[string]*jethttp.Router[Handler])
	for method, group := range m.groups {
		router, ok := jethttp.Compile(group)
		if !ok {
			panic("jethttp: invalid or duplicate " + method + " route")
		}
		table[method] = router
	}
	missing := m.Missing
	methods := slices.Sorted(maps.Keys(table))
	return func(w *Response, r *Request) {
		req := jethttp.Request{Path: []byte(r.URL.Path)}
		method := r.Method
		if method == "HEAD" {
			method = "GET"
		}
		if routes := table[method]; routes != nil {
			if handler, param, found := routes.Match(req); found {
				r.Param = param
				handler(w, r)
				return
			}
		}
		var allow []string
		for _, m := range methods {
			if _, _, ok := table[m].Match(req); ok {
				allow = append(allow, m)
				if m == "GET" {
					allow = append(allow, "HEAD")
				}
			}
		}
		if len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			Error(w, "Method not allowed", 405)
			return
		}
		if missing != nil {
			missing(w, r)
			return
		}
		Error(w, "Not found", 404)
	}
}

func JSON(w *Response, code int, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		Error(w, "Encoding failed", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(b)
}
