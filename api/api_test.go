package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/resource"
)

type record struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

var key = func(r record) int64 { return r.ID }
var columns = []Field[record]{
	Column("id", key),
	Column("name", func(r record) string { return r.Name }),
	Column("active", func(r record) bool { return r.Active }),
}

func TestQuery(t *testing.T) {
	s := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { in.ID = id; return in })}
	for _, r := range []record{{Name: "A", Active: true}, {Name: "B", Active: true}, {Name: "B"}, {Name: "B", Active: true}} {
		if _, err := s.Create(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/products"
	const query = "filter[active]=true&sort=-name"
	q, err := parse(query+"&limit=1", path, columns, key)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Search(t.Context(), q)
	if err != nil || len(rows) != 2 || rows[0].ID != 4 || rows[1].ID != 2 {
		t.Fatal(rows, err)
	}
	cursor, err := q.next(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	q, err = parse("sort=-name&filter[active]=true&cursor="+cursor, path, columns, key)
	if err != nil || q.Limit() != 50 {
		t.Fatal(q.Limit(), err)
	}
	rows, err = s.Search(t.Context(), q)
	if err != nil || len(rows) != 2 || rows[0].ID != 2 || rows[1].ID != 1 {
		t.Fatal(rows, err)
	}
	sql, args := q.PostgreSQL()
	if sql != ` WHERE "active" = $1 AND ("name" COLLATE "C", "id") < ($2, $3) ORDER BY "name" COLLATE "C" DESC, "id" DESC LIMIT $4` || !reflect.DeepEqual(args, []any{true, "B", int64(4), 51}) {
		t.Fatal(sql, args)
	}
	for _, raw := range []string{"limit=0", "limit=101", "limit=1&limit=1", "sort=-", "sort=price", "sort=100%", "filter[id]=0", "filter[id]=x", "filter[active]=yes", "filter[name]=%00", "filter[missing]=x", "cursor=invalid", "cursor=", "after=1", "sort=name&filter[active]=true&cursor=" + cursor, "sort=-name&cursor=" + cursor} {
		if _, err := parse(raw, path, columns, key); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := parse(query+"&cursor="+cursor, "/api/v2/products", columns, key); err == nil {
		t.Error("cursor accepted across versions")
	}
}

func TestProblems(t *testing.T) {
	mux := http.NewServeMux()
	store := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { in.ID = id; return in })}
	for _, version := range []string{"v1", "v2"} {
		a := New(mux, "Test", version)
		Register(a, "products", store, func(*http.Request) (record, error) { return record{}, errors.New("private message") }, key, columns[1:]...)
	}
	h := shanraq.Handler(config.HTTP{}, mux)
	for _, c := range []struct {
		method, path string
		status       int
		code, allow  string
	}{
		{"GET", "v1/products/0", 400, "invalid_id", ""},
		{"GET", "v2/products/4", 404, "not_found", ""},
		{"GET", "v2/missing", 404, "not_found", ""},
		{"GET", "v1/products?limit=101", 400, "invalid_limit", ""},
		{"POST", "v1/products", 500, "internal_error", ""},
		{"PATCH", "v1/products", 405, "method_not_allowed", "GET, HEAD, POST"},
		{"POST", "v1/products/1", 405, "method_not_allowed", "DELETE, GET, HEAD, PUT"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, "/api/"+c.path, nil))
		var p struct {
			Status int    `json:"status"`
			Code   string `json:"code"`
			ID     string `json:"request_id"`
		}
		if json.Unmarshal(w.Body.Bytes(), &p) != nil ||
			p.Status != c.status || w.Code != c.status || p.Code != c.code ||
			p.ID == "" || p.ID != w.Header().Get("X-Request-ID") ||
			w.Header().Get("Allow") != c.allow || w.Header().Get("Content-Type") != "application/problem+json" ||
			w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private message") {
			t.Errorf("%s %s: %d %v %s", c.method, c.path, w.Code, w.Header(), w.Body)
		}
	}
}

func TestCanceledSearch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	store := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { return in })}
	q, err := parse("", "/api/v1/products", columns, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Search(ctx, q); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestProblemEncodingFailure(t *testing.T) {
	for _, p := range []*shanraq.Problem{
		{Status: 400, Code: "bad\xff"},
		{Status: 422, Code: "validation_failed", Fields: map[string]string{"name": "invalid\xff"}},
	} {
		w := httptest.NewRecorder()
		WriteProblem(w, httptest.NewRequest("GET", "/", nil), p)
		var detail struct {
			Code   string `json:"code"`
			Status int    `json:"status"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || w.Code != 500 || detail.Status != 500 || detail.Code != "internal_error" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("expected complete internal error, got %d %q", w.Code, w.Body.String())
		}
	}
}

func TestEndpointEncodingFailure(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusNoContent} {
		h := endpoint(status, func(*http.Request) (record, error) {
			return record{ID: 1, Name: "private\xff"}, nil
		})
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", "/", nil))
		if status == http.StatusNoContent {
			if w.Code != status || w.Body.Len() != 0 {
				t.Fatal("unexpected body for a 204 response")
			}
			continue
		}
		if w.Code != 500 || w.Header().Get("Content-Type") != "application/problem+json" ||
			!strings.Contains(w.Body.String(), `"code":"internal_error"`) || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
