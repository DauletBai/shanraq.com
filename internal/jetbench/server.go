//go:build shanraq_perf

// Package jetbench adapts the same Shanraq application and monitor to
// JetHTTP. Only the app's buffered JSON writer needs the HTTP interface.
package jetbench

import (
	"context"
	"errors"
	"net/http"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jethttp/tcp"
	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

func New(routes []respond.Lookup, host string, m *observe.Monitor) (*tcp.Server, error) {
	if host == "" || m == nil {
		return nil, errors.New("jethttp: host and monitor required")
	}
	handlers := make([]jethttp.Route[*respond.Lookup], 0, len(routes))
	for _, r := range routes {
		if !r.Bounded || r.Send == nil || len(r.Pattern) < 5 || r.Pattern[:4] != "GET " {
			return nil, errors.New("jethttp: bounded JSON route required")
		}
		p := r.Pattern[4:]
		if p == "/{$}" {
			p = "/"
		}
		handlers = append(handlers, jethttp.Route[*respond.Lookup]{Pattern: p, Handler: &r})
	}
	router, ok := jethttp.Compile(handlers)
	if !ok {
		return nil, errors.New("jethttp: unsupported or duplicate route")
	}
	return &tcp.Server{Policy: webpolicy.BufferedHeaders{}.Block(), NewHandler: func(ctx context.Context) tcp.Handler {
		w := &session{scopes: readhttp.NewBenchmarkScopes(ctx), host: host, m: m, router: router}
		return w.handle
	}}, nil
}

type session struct {
	scopes *readhttp.BenchmarkScopes
	host   string
	m      *observe.Monitor
	router *jethttp.Router[*respond.Lookup]
	body   []byte
}

func (s *session) handle(req jethttp.Request) (r tcp.Reply) {
	b, id := s.m.BeginBenchmarkRequest()
	defer func() {
		crashed := recover() != nil
		if crashed {
			r = tcp.Reply{Status: 500, ID: id, Body: []byte(`{"error":"internal_error"}`)}
		}
		n := len(r.Body)
		if req.Head {
			n = 0
		}
		b.Finish(r.Status, n, crashed)
	}()
	if !req.Allows(s.host) {
		return tcp.Reply{Status: 421, ID: id, Body: []byte(`{"error":"invalid_host"}`)}
	}
	h, value, ok := s.router.Match(req)
	if !ok {
		return tcp.Reply{Status: 404, ID: id, Body: []byte(`{"error":"not_found"}`)}
	}
	s.body = s.body[:0]
	if err := s.scopes.Send(s, h, value, id); err != nil || len(s.body) == 0 {
		return tcp.Reply{Status: 500, ID: id, Body: []byte(`{"error":"internal_error"}`)}
	}
	return tcp.Reply{Status: 200, ID: id, Body: s.body}
}

func (s *session) WriteBuffered(status int, media respond.MediaType, body []byte) bool {
	if status != 200 || media != "application/json" || len(body) > 64<<10 || len(s.body) != 0 {
		return false
	}
	s.body = append(s.body, body...)
	return true
}

// Reject any accidental change to the shared buffered-JSON contract.
func (*session) Header() http.Header       { panic("unexpected header access") }
func (*session) WriteHeader(int)           { panic("unexpected status") }
func (*session) Write([]byte) (int, error) { panic("unexpected write") }
