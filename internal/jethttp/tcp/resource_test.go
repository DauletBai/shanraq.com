package tcp

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"shanraq.com/internal/jethttp"
)

func ExampleResource_Routes() {
	type Book struct {
		Title string `json:"title"`
	}
	books := Resource{
		Create: func(ctx context.Context, in Input) Reply {
			var book Book
			if err := in.Decode(&book); err != nil || book.Title == "" {
				return JSON(422, "invalid title")
			}
			// Pass ctx to the application store here.
			return JSON(201, book)
		},
		Get: func(ctx context.Context, in Input) Reply {
			return JSON(200, string(in.Param))
		},
	}
	routes := books.Routes("/books")
	_, err := NewAPI("example.test", time.Second, routes)
	fmt.Println(len(routes), err)
	// Output: 2 <nil>
}

func TestResource(t *testing.T) {
	h := func(_ context.Context, _ Input) Reply { return Reply{Status: 204} }
	all := Resource{h, h, h, h, h, h}
	routes := all.Routes("/books")
	s, err := NewAPI("example.test", time.Second, routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path, method, param, allow string
	}{
		{"/books", "GET", "", ""}, {"/books", "POST", "", ""}, {"/books", "PATCH", "", "GET, HEAD, POST"},
		{"/books/3", "HEAD", "3", ""}, {"/books/3", "GET", "3", ""}, {"/books/3", "DELETE", "3", ""},
		{"/books/3", "PUT", "3", ""}, {"/books/3", "PATCH", "3", ""}, {"/books/3", "POST", "", "GET, HEAD, PUT, PATCH, DELETE"},
	} {
		a, id, allow := s.api.match(jethttp.Request{Path: []byte(test.path)}, test.method)
		if string(id) != test.param || allow != test.allow || (a == nil) != (test.allow != "") {
			t.Fatal(test)
		}
	}
	if _, err := NewAPI("example.test", time.Second, append(routes, routes[0])); err == nil {
		t.Fatal("accepted duplicate")
	}
	if _, err := NewAPI("example.test", time.Second, all.Routes("/")); err != nil {
		t.Fatal(err)
	}
}

func TestMiddlewareAndRetainedContext(t *testing.T) {
	type key struct{}
	var retained context.Context
	var events string
	wraps := 0
	mark := func(name string) Middleware {
		return func(next Action) Action {
			wraps++
			return func(ctx context.Context, in Input) Reply {
				events += name
				defer func() { events += name }()
				return next(context.WithValue(ctx, key{}, name), in)
			}
		}
	}
	h := func(ctx context.Context, in Input) Reply {
		events += "X"
		if ctx.Value(key{}) != "B" || RequestID(ctx) != in.ID || ctx.Err() != nil {
			t.Fatal("lost metadata")
		}
		retained = ctx
		return JSON(200, true)
	}
	routes := Resource{Get: h}.Routes("/books")
	s, err := NewAPI("example.test", time.Second, routes, mark("A"), mark("B"))
	if err != nil {
		t.Fatal(err)
	}
	req := jethttp.Request{Path: []byte("/books/42"), Host: []byte("example.test")}
	var first context.Context
	var id string
	for i := range 128 {
		events = ""
		r, _ := s.api.dispatch(context.Background(), req, "GET", nil)
		if wraps != 2 || events != "ABXBA" || r.Status != 200 || RequestID(retained) != r.ID || context.Cause(retained) != context.Canceled {
			t.Fatal(wraps, events, r)
		}
		if i == 0 {
			first, id = retained, r.ID
		}
	}
	clear(req.Path)
	if RequestID(first) != id || RequestID(context.Background()) != "" {
		t.Fatal("identity changed")
	}
	for _, invalid := range []Middleware{nil, func(Action) Action { return nil }} {
		if _, err := NewAPI("example.test", time.Second, routes, invalid); err == nil {
			t.Fatal("accepted invalid middleware")
		}
	}
	stop := func(Action) Action { return func(context.Context, Input) Reply { return JSON(409, "conflict") } }
	s, err = NewAPI("example.test", time.Second, routes, stop)
	if err != nil {
		t.Fatal(err)
	}
	req.Path = []byte("/books/1")
	events = ""
	if r, _ := s.api.dispatch(context.Background(), req, "GET", nil); r.Status != 409 || events != "" {
		t.Fatal("short circuit failed")
	}
}

func TestRequestParent(t *testing.T) {
	parent, stop := context.WithCancelCause(context.Background())
	ctx, cancel := WithRequest(parent, "first", time.Minute)
	defer cancel()
	err := errors.New("shutdown")
	stop(err)
	if context.Cause(ctx) != err || RequestID(ctx) != "first" || ctx.Err() != context.Canceled {
		t.Fatal("lost parent signal")
	}
	child, done := context.WithCancel(ctx)
	defer done()
	if RequestID(child) != "first" || context.Cause(child) != err {
		t.Fatal("lost propagation")
	}
}

func TestStrictJSON(t *testing.T) {
	var book struct {
		Title string `json:"title"`
	}
	for _, bad := range []string{`{"title":"a","title":"b"}`, `{"title":"a","other":1}`, `{}{}`, `{"title":1}`} {
		if (Input{Body: []byte(bad)}).Decode(&book) == nil {
			t.Fatal(bad)
		}
	}
	if (Input{Body: []byte(`{"title":"A"}`)}).Decode(&book) != nil || book.Title != "A" {
		t.Fatal(book)
	}
	if r := JSON(200, make(chan int)); r.Status != 500 || string(r.Body) != `{"error":"internal_error"}` {
		t.Fatal(r)
	}
}
