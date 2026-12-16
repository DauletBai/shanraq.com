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
