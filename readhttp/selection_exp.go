//go:build shanraq_perf && shanraq_index_control

package readhttp

import (
	"errors"
	"net/http"

	"shanraq.com/config"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
)

type routeSelection struct{ closed *respond.LookupIndex }

// Only one extra full parse per connection. Never use a stale request
// or field slice after the public headers have changed.
type probeBudget struct{ refreshed bool }

func (f *fallback) allowRefresh(p *requestStream) bool {
	return f.closed != nil && !p.refreshed
}

func (p *requestStream) refresh(first *http.Request) bool {
	if first.Host != p.headers.host {
		return false
	}
	p.headers = headerBlock{}
	p.refreshed = true
	return true
}

// NewBenchmarkIndexed creates both dispatch tables from a private copy of
// the same bounded routes. No existing mux, middleware or late registrations
// can add a higher-priority handler behind the index's back.
func NewBenchmarkIndexed(standard *http.Server, cfg config.HTTP, monitor *observe.Monitor, routes []respond.Lookup) (*Server, error) {
	if standard == nil || standard.Handler != nil || monitor == nil || len(routes) == 0 {
		return nil, errors.New("readhttp: expected fresh benchmark server, monitor and bounded routes")
	}
	router := respond.LookupMux{ServeMux: http.NewServeMux(), Index: new(respond.LookupIndex)}
	for _, route := range routes {
		if !route.Bounded || route.Send == nil {
			return nil, errors.New("readhttp: expected bounded lookup")
		}
		router.Handle(route.Pattern, &route)
		router.Index.Add(&route)
	}
	standard.Handler = router
	s, err := NewPublic(standard, cfg, monitor)
	if err != nil {
		return nil, err
	}
	s.native.closed = router.Index
	return s, nil
}

func (f *fallback) matchNative(r *http.Request) respond.LookupMatch {
	if f.closed == nil {
		return (respond.LookupMux{ServeMux: f.routes}).Match(r)
	}
	// lookup already admitted only scanned GET/HEAD paths. Use the owned
	// target for retained IDs, never a slice into the socket buffer.
	if r.URL.RawPath != "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return respond.LookupMatch{}
	}
	route, value := respond.FindLookup(f.closed, r.URL.Path)
	if route == nil {
		return respond.LookupMatch{}
	}
	return respond.LookupMatch{Mux: f.routes, Route: route, Value: value}
}
