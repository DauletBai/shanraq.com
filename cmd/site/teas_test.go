package main

import (
	"encoding/json"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestDemoContract(t *testing.T) {
	h := routes(t.Context(), new(web.Routes))
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	w := web.NewResponse("test")
	h(w, testRequest("GET", "/openapi.json", nil))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &spec) != nil {
		t.Fatal("missing tea contract")
	}
	const base = "/api/v1/teas"
	const sample = `{"name":"Tea","price_tiyn":0,"available":false}`
	for _, op := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", base, "", 200}, {"GET", base + "/{id}", "", 200},
		{"PUT", base + "/{id}", sample, 200}, {"DELETE", base + "/{id}", "", 204},
		{"GET", base + "/{id}", "", 404}, {"POST", base, sample, 201},
	} {
		if spec.Paths[op.path][strings.ToLower(op.method)] == nil {
			t.Errorf("missing %s %s in contract", op.method, op.path)
		}
		w := web.NewResponse("test")
		r := testRequest(op.method, strings.Replace(op.path, "{id}", "1", 1), strings.NewReader(op.body))
		if op.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		h(w, r)
		if w.Code != op.want {
			t.Errorf("%s %s got %d want %d", op.method, op.path, w.Code, op.want)
		}
	}
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"Tea","price_tiyn":0,"available":false}`, 201},
		{`{"name":"A\u0000B","price_tiyn":1,"available":true}`, 422},
		{`{"name":"Tea","price_tiyn":1,"available":null}`, 422},
		{`{"name":"Tea","price_tiyn":1,"available":true,"extra":123}`, 400},
		{`{}`, 422},
	} {
		r := testRequest("POST", base, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		w := web.NewResponse("test")
		h(w, r)
		if w.Code != c.want {
			t.Errorf("%s got %d want %d", c.body, w.Code, c.want)
		}
	}
	prod := siteHandler(t.Context(), new(web.Routes), true)
	for _, path := range []string{base, "/examples/realtime", "/live/client.js", "/live/almaty/sse", "/live/astana/ws", "/api/docs", "/openapi.json", "/api/docs/ui/explorer.js"} {
		w := web.NewResponse("test")
		prod(w, testRequest("GET", path, nil))
		if w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestTeaPagination(t *testing.T) {
	h := routes(t.Context(), new(web.Routes))
	for _, tc := range []struct{ query, next string }{{"?limit=2", "2"}, {"?limit=2&after=2", ""}, {"?limit=4", ""}} {
		w := web.NewResponse("test")
		h(w, testRequest("GET", "/api/v1/teas"+tc.query, nil))
		if w.Code != 200 || w.Header().Get("X-Next-After") != tc.next {
			t.Errorf("pagination %s: %d %q", tc.query, w.Code, w.Header().Get("X-Next-After"))
		}
	}
}
