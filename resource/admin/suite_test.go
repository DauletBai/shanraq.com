package admin

import (
	"crypto/rand"
	"database/sql"
	"net/url"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestSuiteScope(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	db := new(sql.DB)
	customers := &Panel{name: "customers", db: db, key: key}
	orders := &Panel{name: "orders", db: db, key: key, fields: []Field{{Name: "customer_id", Target: "customers"}}}
	for _, bad := range [][]*Panel{
		nil, {nil}, {orders}, {orders, orders, customers},
		{customers, {name: "other", db: new(sql.DB), key: key}},
		{customers, {name: "other", db: db, key: make([]byte, 32)}},
		{customers, {name: "other", db: db, key: key, workspace: "other"}},
	} {
		if _, err := NewSuite("sales-desk", bad...); err == nil {
			t.Fatal("accepted inconsistent suite")
		}
	}
	build := func(name string, panels ...*Panel) *Suite {
		t.Helper()
		s, err := NewSuite(name, panels...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := build("sales-desk", orders, customers)
	a, b := s.panels[0], s.panels[1]
	if a.scope() != b.scope() || a.scope() != build("sales-desk", customers, orders).scope {
		t.Fatal("model order should not affect team roles")
	}
	if a.scope() == build("sales-desk", customers).scope || a.scope() == build("other", orders, customers).scope {
		t.Fatal("role shared across separate suites")
	}
	if identifier.MatchString(a.scope()) || orders.scope() != "orders" || customers.metadata() != nil {
		t.Fatal("unexpected permission scope")
	}
	editor, err := a.resolve(t.Context(), nil, "editor")
	if err != nil || b.roleName(editor.Roles[0], nil) != "editor" {
		t.Fatal("shared editor grant")
	}
	if _, err := b.sessions(db, "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestSuiteRouting(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	db := new(sql.DB)
	s, err := NewSuite("sales", &Panel{name: "orders", db: db, key: key}, &Panel{name: "customers", db: db, key: key})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.panels[0].handler()
	if err != nil {
		t.Fatal(err)
	}
	dispatch := selectPanel(map[string]web.Handler{"orders": h, "customers": func(w *web.Response, _ *web.Request) { w.WriteHeader(204) }}, "orders")
	for _, tc := range []struct {
		method, path string
		models       []string
		code         int
	}{
		{"GET", "/", nil, 200}, {"GET", "/model", nil, 401}, {"GET", "/auth/me", nil, 401},
		{"GET", "/access", []string{"orders"}, 401}, {"GET", "/access", nil, 400},
		{"GET", "/overview", []string{"orders"}, 401}, {"GET", "/records", []string{"customers"}, 204},
		{"GET", "/records", nil, 400}, {"POST", "/records", nil, 400}, {"GET", "/model", []string{"unknown"}, 400},
		{"GET", "/records", []string{"orders", "customers"}, 400}, {"POST", "/records", []string{"customers,orders"}, 400},
	} {
		r := web.RequestForTest(t.Context(), tc.method, &url.URL{Path: tc.path, Host: "localhost:18444"}, nil)
		for _, m := range tc.models {
			r.Header.Add("X-Shanraq-Model", m)
		}
		w := web.NewResponse("test")
		dispatch(w, r)
		if w.Code != tc.code {
			t.Errorf("%+v got %d", tc, w.Code)
		}
	}
}
