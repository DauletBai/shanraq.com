package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"shanraq.com/auth"
)

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/orders", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestBadCart(t *testing.T) {
	h := routes(nil)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"total_cents":1}`, 400},
		{strings.Repeat(" ", 4097) + "{}", 413},
		{`{"request_id":"x","lines":[]}`, 422},
		{cart(1, `{"id":1,"quantity":-1}`), 422},
		{cart(1, `{"id":1,"quantity":1},{"id":1,"quantity":1}`), 422},
		{cart(1, `{"id":1,"quantity":1,"cents":1}`), 400},
	} {
		if w := post(h, tc.body); w.Code != tc.status {
			t.Errorf("expected %d, got %d %s", tc.status, w.Code, w.Body)
		}
	}
}

func cart(n int, lines string) string {
	return fmt.Sprintf(`{"request_id":"08a6fa36-c166-42ad-9628-%012d","lines":[%s]}`, n, lines)
}

func TestCheckout(t *testing.T) {
	dsn := os.Getenv("SHOP_TEST_DSN")
	if dsn == "" {
		t.Skip("run make test-shop with a private PostgreSQL cluster")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := routes(db)
	const pair = `{"id":2,"quantity":2},{"id":1,"quantity":1}`
	// Even a failure on the second item must restore the first item's stock.
	w := post(h, cart(1, `{"id":1,"quantity":1},{"id":2,"quantity":20}`))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "stock_unavailable") {
		t.Fatal(w.Code, w.Body)
	}
	check := func(orders, stock int) {
		t.Helper()
		var n, s int
		if err := db.QueryRow("SELECT (SELECT count(*) FROM orders WHERE customer IS NULL),stock FROM products WHERE id=1").Scan(&n, &s); err != nil || n != orders || s != stock {
			t.Fatal(n, s, err)
		}
	}
	check(0, 12)
	replies := make(chan *httptest.ResponseRecorder, 12)
	for range 8 {
		go func() { replies <- post(h, cart(2, pair)) }()
	}
	var first []byte
	for range 8 {
		w := <-replies
		if first == nil {
			first = w.Body.Bytes()
		}
		if w.Code != 200 || !bytes.Equal(first, w.Body.Bytes()) || !bytes.Contains(first, []byte(`"total_cents":4100`)) {
			t.Fatal(w.Code, w.Body)
		}
	}
	check(1, 11)
	if w := post(h, cart(2, `{"id":1,"quantity":1}`)); w.Code != 409 {
		t.Fatal(w.Code)
	}
	for i := range 12 {
		go func() { replies <- post(h, cart(10+i, `{"id":1,"quantity":1}`)) }()
	}
	ok := 0
	for range 12 {
		w := <-replies
		switch w.Code {
		case 200:
			ok++
		case 409:
		default:
			t.Fatal(w.Code, w.Body)
		}
	}
	if ok != 11 {
		t.Fatal(ok)
	}
	check(12, 0)
}

func TestDemoBrand(t *testing.T) {
	h := routes(nil)
	get := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	page := get("/")
	for _, path := range []string{"/assets/brand/shanraq.svg", "/assets/brand/shanraq-light.svg"} {
		svg := get(path)
		if !strings.Contains(page, path) || !strings.Contains(svg, "@keyframes heartbeat") || !strings.Contains(svg, "prefers-reduced-motion") {
			t.Errorf("missing animated brand or reduced motion for %s", path)
		}
	}
}

func TestAccountStore(t *testing.T) {
	dsn := os.Getenv("SHOP_TEST_DSN")
	if dsn == "" {
		t.Skip("run bash demo.sh test with a fresh cluster")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := routes(db)
	request := func(cookie *http.Cookie, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Shanraq-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d want %d: %s", path, w.Code, status, w.Body)
		}
		return w
	}
	signIn := func(name string) *http.Cookie {
		body := fmt.Sprintf(`{"username":%q,"password":"local fictional demo account"}`, name)
		request(nil, "/auth/register", body, 201)
		if name == "keeper" {
			if err := sessions(db).SetAccess(t.Context(), name, auth.Access{Roles: []string{"admin"}}); err != nil {
				t.Fatal(err)
			}
		}
		w := request(nil, "/auth/login", body, 204)
		c := w.Result().Cookies()[0]
		if !c.Secure || !c.HttpOnly {
			t.Fatal("session cookie flags")
		}
		return c
	}
	buyer, other, manager := signIn("customer1"), signIn("customer2"), signIn("keeper")
	const products = "/api/admin/products"
	const admin = "/api/admin/orders"
	const history = "/api/account/orders"
	request(nil, products, "", 401)
	request(other, products, "{}", 403)
	request(other, admin, "", 403)
	request(manager, products, `{"name":"Sample","origin":"Japan","cents":900,"stock":2}`, 200)
	request(nil, "/products/4", "", 200)
	request(nil, "/products/999", "", 404)
	body := cart(999, `{"id":4,"quantity":2}`)
	request(buyer, history, strings.Replace(body, "{", `{"expected_total_cents":100,`, 1), 409)
	order := request(buyer, history, body, 200)
	var rec receipt
	if err := json.Unmarshal(order.Body.Bytes(), &rec); err != nil || rec.Total != 1800 {
		t.Fatal(err, rec)
	}
	request(other, history, body, 409)
	request(nil, "/api/orders", body, 409)
	if got := request(other, history, "", 200).Body.String(); strings.TrimSpace(got) != "[]" {
		t.Fatal("exposed another account's order")
	}
	if !strings.Contains(request(buyer, history, "", 200).Body.String(), "Sample") {
		t.Fatal("missing order")
	}
	const stale = `{"id":4,"version":1,"name":"Updated","origin":"Japan","stock":2,"cents":1000}`
	request(manager, products, stale, 409)
	change := fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, rec.ID)
	request(buyer, admin, change, 403)
	request(manager, admin, strings.Replace(change, "cancelled", "completed", 1), 422)
	request(manager, admin, change, 200)
	request(manager, admin, change, 409)
	var stock int
	if err := db.QueryRow("SELECT stock FROM products WHERE id=4").Scan(&stock); err != nil || stock != 2 {
		t.Fatal("restock", stock, err)
	}
	request(manager, products, `{"id":4,"version":3,"name":"Updated","origin":"Japan","stock":2,"cents":1000,"archived":true}`, 200)
	request(nil, "/products/4", "", 404)
	request(buyer, history, cart(998, `{"id":4,"quantity":1}`), 409)
	if got := request(buyer, history, "", 200).Body.String(); !strings.Contains(got, "Sample") || !strings.Contains(got, "cancelled") {
		t.Fatal("order history changed", got)
	}
	request(buyer, "/auth/logout", "{}", 204)
	request(buyer, history, "", 401)
}
