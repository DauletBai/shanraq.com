package respond

import (
	"context"
	"net/http"
	"path"
	"strings"
)

// Lookup is compiled once for both ServeMux and direct public reads.
// Literal is the exact path or the prefix up to the final wildcard.
type Lookup struct {
	Pattern, Key, Literal string
	Bounded               bool // explicitly eligible for automatic loopback dispatch
	Send                  func(http.ResponseWriter, context.Context, string) error
	fail                  func(http.ResponseWriter, *http.Request, error)
}

func NewLookup[T any](pattern string, fn func(context.Context, string) (T, error), fail func(http.ResponseWriter, *http.Request, error)) *Lookup {
	if fn == nil || !strings.HasPrefix(pattern, "/") || path.Clean(pattern) != pattern {
		panic("shanraq: expected a handler and a clean absolute path")
	}
	key, literal := "", pattern
	if i := strings.IndexByte(pattern, '{'); i >= 0 {
		if pattern[i-1] != '/' || !strings.HasSuffix(pattern, "}") {
			panic("shanraq: expected a final path wildcard")
		}
		key, literal = pattern[i+1:len(pattern)-1], pattern[:i]
		if key == "" || key == "$" || strings.ContainsAny(key, "./{}") {
			panic("shanraq: expected a single named path segment")
		}
	}
	if strings.ContainsAny(literal, "%?#} \t\r\n") {
		panic("shanraq: invalid literal path")
	}
	if pattern == "/" {
		pattern = "/{$}"
	}
	write := JSONWriter[T](http.StatusOK)
	route := &Lookup{Pattern: "GET " + pattern, Key: key, Literal: literal, fail: fail}
	route.Send = func(w http.ResponseWriter, ctx context.Context, value string) error {
		result, err := fn(ctx, value)
		if err != nil {
			return err
		}
		return write(w, result)
	}
	return route
}

func (route *Lookup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var value string
	if route.Key != "" {
		value = r.PathValue(route.Key)
	}
	if err := route.Send(w, r.Context(), value); err != nil {
		route.fail(w, r, err)
	}
}

// LookupIndex contains only typed routes. Build it at registration time.
// A general ServeMux must still confirm the winner, including host-specific
// and HEAD overrides. A closed public router has no other registrations.
type LookupIndex struct {
	exact, prefix map[string]*Lookup
	singlePrefix  *Lookup
}

func (idx *LookupIndex) Add(route *Lookup) {
	if route.Key == "" {
		if idx.exact == nil {
			idx.exact = make(map[string]*Lookup)
		}
		idx.exact[route.Literal] = route
		return
	}
	// Promote the first wildcard to a map only on a second distinct prefix.
	if idx.prefix == nil {
		first := idx.singlePrefix
		if first == nil || first.Literal == route.Literal {
			idx.singlePrefix = route
			return
		}
		idx.prefix = map[string]*Lookup{first.Literal: first}
		idx.singlePrefix = nil
	}
	idx.prefix[route.Literal] = route
}

func (idx *LookupIndex) Len() int {
	if idx.singlePrefix != nil {
		return len(idx.exact) + 1
	}
	return len(idx.exact) + len(idx.prefix)
}

// FindLookup accepts a decoded path or an already scanned transport buffer.
// Map probes borrow the bytes. A returned parameter must outlive the buffer.
func FindLookup[P string | []byte](idx *LookupIndex, path P) (*Lookup, string) {
	if idx.exact != nil {
		if route := idx.exact[string(path)]; route != nil {
			return route, ""
		}
	}
	if route := idx.singlePrefix; route != nil {
		return lookupWildcard(route, path)
	}
	if idx.prefix == nil {
		return nil, ""
	}
	i := len(path)
	for i > 0 && path[i-1] != '/' {
		i--
	}
	route := idx.prefix[string(path[:i])]
	if route == nil || i == len(path) {
		return nil, ""
	}
	return lookupSegment(route, path[i:])
}

func lookupWildcard[P string | []byte](route *Lookup, path P) (*Lookup, string) {
	n := len(route.Literal)
	if len(path) <= n || string(path[:n]) != route.Literal {
		return nil, ""
	}
	for i := n; i < len(path); i++ {
		if path[i] == '/' {
			return nil, ""
		}
	}
	return lookupSegment(route, path[n:])
}

func lookupSegment[P string | []byte](route *Lookup, segment P) (*Lookup, string) {
	if string(segment) == "." || string(segment) == ".." {
		return nil, ""
	}
	return route, string(segment)
}

// LookupMux rules out misses before ServeMux.Handler can build a throwaway
// redirect or error handler. ServeMux still decides every candidate match.
type LookupMux struct {
	*http.ServeMux
	Index *LookupIndex
}

// LookupMatch belongs to one request and the exact ServeMux that selected
// its handler. It carries the immutable argument through the policy check.
type LookupMatch struct {
	Mux   *http.ServeMux
	Route *Lookup
	Value string
}

// Match resolves a typed route on either transport. An indexed application
// can rule out misses before asking ServeMux to construct an error handler.
// A transport with only the underlying ServeMux must check the winner first.
func (m LookupMux) Match(r *http.Request) LookupMatch {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawPath != "" || r.RequestURI == "*" {
		return LookupMatch{}
	}
	var candidate *Lookup
	var value string
	if m.Index != nil {
		candidate, value = FindLookup(m.Index, r.URL.Path)
		if candidate == nil {
			return LookupMatch{}
		}
	}
	h, pattern := m.Handler(r)
	route, ok := h.(*Lookup)
	if !ok || route == nil || pattern != route.Pattern {
		return LookupMatch{}
	}
	if m.Index == nil {
		if route.Key == "" {
			if r.URL.Path != route.Literal {
				return LookupMatch{}
			}
			candidate = route
		} else {
			candidate, value = lookupWildcard(route, r.URL.Path)
		}
	}
	if route != candidate {
		return LookupMatch{}
	}
	return LookupMatch{Mux: m.ServeMux, Route: route, Value: value}
}

// SendContext materializes a request only if error handling needs one.
// A failed lookup must never cause the callback to run a second time.
func (route *Lookup) SendContext(w http.ResponseWriter, r *http.Request, ctx context.Context, value string) {
	if err := route.Send(w, ctx, value); err != nil {
		// Setting a path value on a shallow copy could mutate an outer mux.
		route.Fail(w, r.Clone(ctx), value, err)
	}
}

// Fail supplies identical route metadata to either transport. The caller
// owns the request and must have installed the callback's context.
func (route *Lookup) Fail(w http.ResponseWriter, req *http.Request, value string, err error) {
	req.Pattern = route.Pattern
	if route.Key != "" {
		req.SetPathValue(route.Key, value)
	}
	route.fail(w, req, err)
}
