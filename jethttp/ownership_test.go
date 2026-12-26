package jethttp_test

import (
	"bufio"
	"context"
	"net/url"
	"strings"
	"testing"

	"shanraq.com/jethttp"
)

func TestInputOwnership(t *testing.T) {
	path := []byte("/books/42")
	in := jethttp.Input{
		Path: path, Param: path[7:], Body: []byte("123"),
		Query:  url.Values{"tag": {"a", "b"}, "empty": {}, "nil": nil},
		Method: "POST", Subject: "author", ID: "id", NoCache: true,
	}
	p, id, saved := in.PathString(), in.ParamString(), in.Clone()
	copy(path, "/books/99")
	in.Body[0] = '9'
	in.Query["tag"][1] = "changed"
	delete(in.Query, "empty")
	if p != "/books/42" || id != "42" || string(saved.Path) != p || string(saved.Param) != id || string(saved.Body) != "123" {
		t.Fatal("request bytes changed", saved, p, id)
	}
	if saved.Query["tag"][1] != "b" || saved.Query["empty"] == nil || !saved.Query.Has("nil") || saved.Query["nil"] != nil {
		t.Fatal("query changed", saved.Query)
	}
	if saved.Subject != "author" || saved.Method != "POST" || saved.ID != "id" || !saved.NoCache {
		t.Fatal(saved, p, id)
	}
	saved.Path[7] = '0'
	if string(saved.Param) != "42" {
		t.Fatal("clone aliases path and parameter")
	}
	zero := (jethttp.Input{}).Clone()
	if zero.Query != nil || zero.Path != nil || zero.Body != nil || zero.Param != nil || zero.ParamString() != "" || zero.PathString() != "" {
		t.Fatal(zero)
	}
}

func TestInputKeepAliveOwnership(t *testing.T) {
	type record struct {
		path, param string
		saved       jethttp.Input
		bounded     bool
	}
	records := make(chan record, 2)
	_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true}, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		records <- record{in.PathString(), in.ParamString(), in.Clone(), cap(in.Path) == len(in.Path) && cap(in.Param) == len(in.Param)}
		return jethttp.JSON(200, true)
	})
	c := dial(t, addr)
	br := bufio.NewReader(c)
	for _, id := range []string{"42", "99"} {
		write(t, c, strings.Replace(get, "42", id, 1))
		read(t, br, "GET", 200)
	}
	for _, id := range []string{"42", "99"} {
		r := wait(t, records)
		if !r.bounded || r.path != "/books/"+id || r.param != id || string(r.saved.Path) != r.path || string(r.saved.Param) != id || r.saved.HTMLBuffer() != nil {
			t.Fatal(r)
		}
	}
}
