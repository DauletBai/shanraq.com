package jethttp

// Route matches one exact path or a final named segment such as /items/{id}.
type Route[T any] struct {
	Pattern string
	Handler T
}

// Router is immutable after compilation. Exact paths take precedence.
type Router[T any] struct {
	exact, prefix map[string]T
	single        string
	handler       T
}

// Compile refuses ambiguous or unsupported patterns before serving.
func Compile[T any](routes []Route[T]) (*Router[T], bool) {
	if len(routes) == 0 {
		return nil, false
	}
	r := &Router[T]{exact: make(map[string]T), prefix: make(map[string]T)}
	for _, route := range routes {
		p, table := route.Pattern, r.exact
		if len(p) > 0 && p[len(p)-1] == '}' {
			i := len(p) - 1
			for i > 0 && p[i] != '/' {
				i--
			}
			if len(p)-i < 4 || p[i] != '/' || p[i+1] != '{' || (i > 0 && (p[i-1] == '/' || !validPath(p[:i]))) {
				return nil, false
			}
			for j := i + 2; j < len(p)-1; j++ {
				c := p[j]
				if !alpha(c) && c != '_' && !(j > i+2 && digit(c)) {
					return nil, false
				}
			}
			p, table = p[:i+1], r.prefix
		} else if !validPath(p) {
			return nil, false
		}
		if _, dup := table[p]; dup {
			return nil, false
		}
		table[p] = route.Handler
	}
	if len(r.prefix) <= 1 {
		for p, h := range r.prefix {
			r.single, r.handler = p, h
		}
		r.prefix = nil
	}
	return r, true
}

// Match expects a parsed path. Copy the parameter before a handler can
// retain it. No application string aliases a mutable network buffer.
func (r *Router[T]) Match(req Request) (T, string, bool) {
	h, segment, ok := r.MatchBytes(req)
	return h, string(segment), ok
}

// MatchBytes borrows a read-only segment until dispatch returns. Use Match
// for a handler that may retain a parameter. Exact matches have no segment.
func (r *Router[T]) MatchBytes(req Request) (T, []byte, bool) {
	path := req.Path
	if h, ok := r.exact[string(path)]; ok {
		return h, nil, true
	}
	var zero T
	if r.single != "" {
		i := len(r.single)
		if len(path) <= i || string(path[:i]) != r.single {
			return zero, nil, false
		}
		for _, c := range path[i:] {
			if c == '/' {
				return zero, nil, false
			}
		}
		return r.handler, path[i:len(path):len(path)], true
	}
	if r.prefix == nil {
		return zero, nil, false
	}
	i := len(path)
	for i > 0 && path[i-1] != '/' {
		i--
	}
	if h, ok := r.prefix[string(path[:i])]; ok && i < len(path) {
		return h, path[i:len(path):len(path)], true
	}
	return zero, nil, false
}
