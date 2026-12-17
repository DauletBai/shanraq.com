package respond

import (
	"context"
	"testing"
)

func TestLookupIndex(t *testing.T) {
	fn := func(context.Context, string) (string, error) { return "", nil }
	var routes LookupIndex
	item := NewLookup("/items/{id}", fn, nil)
	literal := NewLookup("/items/new", fn, nil)
	nested := NewLookup("/items/a/{id}", fn, nil)
	root := NewLookup("/{id}", fn, nil)
	routes.Add(literal)
	check := func(path string, want *Lookup, id string) {
		t.Helper()
		p := []byte(path)
		fromWire, wireID := FindLookup(&routes, p)
		clear(p)
		fromURL, urlID := FindLookup(&routes, path)
		if fromWire != want || fromURL != want || wireID != id || urlID != id {
			t.Errorf("%d routes, path %q: got wire %p %q, URL %p %q", routes.Len(), path, fromWire, wireID, fromURL, urlID)
		}
	}
	check("/items/new", literal, "")
	check("/items/abc", nil, "")
	for i, route := range []*Lookup{item, nested, root} {
		routes.Add(route)
		if routes.Len() != i+2 {
			t.Fatalf("got %d routes, want %d", routes.Len(), i+2)
		}
		check("/items/abc", item, "abc")
		check("/items/new", literal, "")
		for _, path := range []string{"/", "/items/", "/items/.", "/items/..", "/items/abc/", "/other/42"} {
			check(path, nil, "")
		}
		if i == 0 {
			check("/items/a/b", nil, "")
		} else {
			check("/items/a/b", nested, "b")
		}
	}
	check("/books", root, "books")
}
