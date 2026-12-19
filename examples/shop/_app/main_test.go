package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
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
	var catalog []product
	if err := json.Unmarshal(request(nil, "/api/products", "", 200).Body.Bytes(), &catalog); err != nil || len(catalog) != 6 {
		t.Fatal(err, catalog)
	}
	for i, price := range []int{2430, 3250, 2350} {
		base, large := catalog[i], catalog[i+3]
		if base.Variant != "100 g" || large.Parent != base.ID || large.Variant != "250 g" || large.Sale != price || large.Stock < 1 {
			t.Fatal(base, large)
		}
	}
	var sample product
	created := request(manager, products, `{"name":"Sample","origin":"Japan","cents":900,"stock":2}`, 200)
	if err := json.Unmarshal(created.Body.Bytes(), &sample); err != nil || sample.ID == 0 {
		t.Fatal(err, sample)
	}
	path := fmt.Sprintf("/products/%d", sample.ID)
	request(nil, path, "", 200)
	request(nil, "/products/999", "", 404)
	body := cart(999, fmt.Sprintf(`{"id":%d,"quantity":2}`, sample.ID))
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
	stale := fmt.Sprintf(`{"id":%d,"version":1,"name":"Updated","origin":"Japan","stock":2,"cents":1000}`, sample.ID)
	request(manager, products, stale, 409)
	change := fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, rec.ID)
	request(buyer, admin, change, 403)
	request(manager, admin, strings.Replace(change, "cancelled", "completed", 1), 422)
	request(manager, admin, change, 200)
	request(manager, admin, change, 409)
	var stock int
	if err := db.QueryRow("SELECT stock FROM products WHERE id=$1", sample.ID).Scan(&stock); err != nil || stock != 2 {
		t.Fatal("restock", stock, err)
	}
	request(manager, products, fmt.Sprintf(`{"id":%d,"version":3,"name":"Updated","origin":"Japan","stock":2,"cents":1000,"archived":true}`, sample.ID), 200)
	request(nil, path, "", 404)
	request(buyer, history, cart(998, fmt.Sprintf(`{"id":%d,"quantity":1}`, sample.ID)), 409)
	if got := request(buyer, history, "", 200).Body.String(); !strings.Contains(got, "Sample") || !strings.Contains(got, "cancelled") {
		t.Fatal("order history changed", got)
	}
	// A child SKU has its own stock, photo, discount and immutable receipt label.
	request(other, "/api/admin/storefront", "{}", 403)
	const settings = `{"name":"Spring","headline":"Spring teas","intro":"Choose a tea","accent":"green","currency":"KZT","version":1}`
	request(manager, "/api/admin/storefront", strings.Replace(settings, "KZT", "BAD", 1), 422)
	request(manager, "/api/admin/storefront", settings, 200)
	request(manager, "/api/admin/storefront", settings, 409)
	if !strings.Contains(request(nil, "/api/storefront", "", 200).Body.String(), `"accent":"green"`) {
		t.Fatal("settings not persisted")
	}
	const sku = `{"parent_id":1,"name":"Morning Assam","variant":"Trial","category":"Black tea","origin":"India","cents":105,"stock":2,"discount":10}`
	request(manager, products, strings.Replace(sku, `"discount":10`, `"discount":91`, 1), 422)
	request(manager, products, strings.Replace(sku, `"parent_id":1`, `"parent_id":4`, 1), 409)
	var p product
	if err := json.Unmarshal(request(manager, products, sku, 200).Body.Bytes(), &p); err != nil || p.Sale != 95 || p.Parent != 1 {
		t.Fatal(p, err)
	}
	request(manager, products, strings.Replace(sku, "Trial", "trial", 1), 409)
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	save := func(edit productEdit, status int) {
		raw, err := json.Marshal(edit)
		if err != nil {
			t.Fatal(err)
		}
		w := request(manager, products, string(raw), status)
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
		}
	}
	save(productEdit{product: p, Photo: []byte("bad")}, 422)
	save(productEdit{product: p, Photo: photo.Bytes()}, 200)
	url := fmt.Sprintf("/api/products/%d/photo", p.ID)
	if !p.HasPhoto || request(nil, url, "", 200).Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("invalid photo response")
	}
	p.Description = "Test"
	save(productEdit{product: p}, 200)
	request(nil, url, "", 200)
	save(productEdit{product: p, RemovePhoto: true}, 200)
	request(nil, url, "", 404)
	buy := cart(777, fmt.Sprintf(`{"id":%d,"quantity":2}`, p.ID))
	request(buyer, history, strings.Replace(buy, "{", `{"expected_total_cents":210,`, 1), 409)
	got := request(buyer, history, buy, 200)
	if err := json.Unmarshal(got.Body.Bytes(), &rec); err != nil || rec.Total != 190 {
		t.Fatal(rec, err)
	}
	const cancel = history + "/cancel"
	change = fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, rec.ID)
	request(nil, cancel, change, 401)
	request(other, cancel, change, 409)
	request(buyer, cancel, strings.Replace(change, "cancelled", "processing", 1), 422)
	request(buyer, cancel, change, 200)
	request(buyer, cancel, change, 409)
	request(manager, admin, change, 409)
	if err := db.QueryRow("SELECT stock,version FROM products WHERE id=$1", p.ID).Scan(&p.Stock, &p.Version); err != nil || p.Stock != 2 {
		t.Fatal(p, err)
	}
	p.Variant = "New option"
	p.Discount = 0
	save(productEdit{product: p}, 200)
	if !strings.Contains(request(buyer, history, "", 200).Body.String(), "Morning Assam · Trial") || request(buyer, history, buy, 200).Body.String() != got.Body.String() {
		t.Fatal("receipt changed after edit")
	}
	var purchases []purchase
	if err := json.Unmarshal(request(buyer, history, "", 200).Body.Bytes(), &purchases); err != nil || len(purchases) != 2 {
		t.Fatal(err, purchases)
	}
	var lines []struct {
		ID, Quantity, Cents int
		Name                string
	}
	if err := json.Unmarshal(purchases[0].Lines, &lines); err != nil || len(lines) != 1 || lines[0].ID != p.ID || lines[0].Quantity != 2 || lines[0].Cents != 95 || lines[0].Name != "Morning Assam · Trial" {
		t.Fatal(err, string(purchases[0].Lines))
	}
	// Processing and cancellation must have exactly one winner.
	again := cart(778, fmt.Sprintf(`{"id":%d,"quantity":1}`, p.ID))
	if err := json.Unmarshal(request(buyer, history, again, 200).Body.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	change = fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, rec.ID)
	results := make(chan int, 2)
	race := func(cookie *http.Cookie, path, body string) {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Shanraq-Request", "1")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		results <- w.Code
	}
	go race(buyer, cancel, change)
	go race(manager, admin, strings.Replace(change, "cancelled", "processing", 1))
	if a, b := <-results, <-results; !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatal(a, b)
	}
	request(buyer, cancel, change, 409)
	request(buyer, cancel, strings.Replace(change, "placed", "processing", 1), 422)
	var status string
	if err := db.QueryRow("SELECT status,stock FROM orders,products WHERE orders.id=$1 AND products.id=$2", rec.ID, p.ID).Scan(&status, &stock); err != nil || !(status == "processing" && stock == 1 || status == "cancelled" && stock == 2) {
		t.Fatal(err, status, stock)
	}
	t.Run("InventoryAndSales", func(t *testing.T) {
		checkOperations(t, db, buyer, manager, request)
	})
	checkRewards(t, db, h, other, manager, request)
	request(buyer, "/auth/logout", "{}", 204)
	request(buyer, history, "", 401)
}

func checkOperations(t *testing.T, db *sql.DB, buyer, manager *http.Cookie, request func(*http.Cookie, string, string, int) *httptest.ResponseRecorder) {
	const stock = "/api/admin/inventory"
	const sales = "/api/admin/sales"
	const checkout = "/api/account/orders"
	for _, path := range []string{stock, sales} {
		request(nil, path, "", 401)
		request(buyer, path, "", 403)
	}
	request(nil, stock, "{}", 401)
	request(buyer, stock, "{}", 403)
	request(manager, sales+"?days=-1", "", 400)
	request(manager, stock, `{"id":4,"version":1,"stock":1}`, 422)
	request(manager, stock, `{"id":4,"version":1,"stock":-1,"low_stock":2}`, 422)
	request(manager, stock, `{"id":4,"version":1,"stock":4,"low_stock":1000001}`, 422)
	item := func() inventoryItem {
		t.Helper()
		var list []inventoryItem
		if err := json.Unmarshal(request(manager, stock, "", 200).Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.ID == 4 {
				return p
			}
		}
		t.Fatal("missing variant")
		return inventoryItem{}
	}
	p := item()
	update := fmt.Sprintf(`{"id":4,"version":%d,"stock":9,"low_stock":7}`, p.Version)
	request(manager, stock, update, 200)
	request(manager, stock, update, 409)
	p = item()
	if p.Stock != 9 || p.Low != 7 {
		t.Fatal(p)
	}
	const lines = `{"id":4,"quantity":2},{"id":3,"quantity":1}`
	request(buyer, checkout, strings.Replace(cart(801, lines), "{", `{"expected_total_cents":1,`, 1), 409)
	if after := item(); after.Version != p.Version || !bytes.Equal(p.Changes, after.Changes) {
		t.Fatal("rolled back movement")
	}
	var rec receipt
	if err := json.Unmarshal(request(buyer, checkout, cart(802, lines), 200).Body.Bytes(), &rec); err != nil || rec.Total != 5910 {
		t.Fatal(err, rec)
	}
	request(manager, stock, fmt.Sprintf(`{"id":4,"version":%d,"stock":9,"low_stock":0}`, p.Version), 409)
	var changes []struct{ Before, After int }
	p = item()
	if err := json.Unmarshal(p.Changes, &changes); err != nil || p.Stock != 7 || len(changes) != 2 || changes[0].Before != 9 || changes[0].After != 7 {
		t.Fatal(err, string(p.Changes))
	}
	transition := func(from, to string) {
		request(manager, "/api/admin/orders", fmt.Sprintf(`{"id":%d,"from":"%s","to":"%s"}`, rec.ID, from, to), 200)
	}
	report := func(days, units int) {
		t.Helper()
		var data struct {
			Units, Cancelled, Open int
			Daily                  []struct{ Orders, Cents int }
			Top                    []struct {
				ID, Units, Cents int
				Name             string
			}
		}
		raw := request(manager, fmt.Sprintf("%s?days=%d", sales, days), "", 200).Body.Bytes()
		if err := json.Unmarshal(raw, &data); err != nil || data.Units != units || data.Cancelled < 2 {
			t.Fatal(err, string(raw))
		}
		if units == 0 {
			if len(data.Daily) != 0 || len(data.Top) != 0 {
				t.Fatal(string(raw))
			}
		} else if len(data.Daily) != 1 || data.Daily[0].Orders != 1 || data.Daily[0].Cents != 5910 || len(data.Top) != 2 || data.Top[0].ID != 4 || data.Top[0].Units != 2 || data.Top[0].Cents != 4860 || data.Top[0].Name != "Morning Assam · 250 g" {
			t.Fatal(string(raw))
		}
	}
	transition("placed", "processing")
	report(7, 0)
	transition("processing", "completed")
	report(7, 3)
	if _, err := db.Exec("UPDATE products SET cents=100,archived=true WHERE id=4"); err != nil {
		t.Fatal(err)
	}
	request(manager, stock, fmt.Sprintf(`{"id":4,"version":%d,"stock":0,"low_stock":0}`, p.Version), 409)
	if _, err := db.Exec("UPDATE orders SET created_at=now()-interval '10 days' WHERE id=$1", rec.ID); err != nil {
		t.Fatal(err)
	}
	report(7, 0)
	report(30, 3)
	report(90, 3)
}

func checkRewards(t *testing.T, db *sql.DB, h http.Handler, buyer, manager *http.Cookie, request func(*http.Cookie, string, string, int) *httptest.ResponseRecorder) {
	const promos = "/api/admin/promotions"
	const orders = "/api/account/orders"
	const balance = "/api/account/rewards"
	const code = `{"code":"Tea10","percent":10,"minimum_cents":3000,"expires":"2099-12-31","active":true}`
	request(nil, balance, "", 401)
	request(buyer, promos, "", 403)
	request(buyer, promos, code, 403)
	request(manager, promos, strings.Replace(code, "2099", "2001", 1), 422)
	request(manager, promos, code, 200)
	request(manager, promos, strings.Replace(code, ":10,", ":20,", 1), 409)
	request(nil, "/api/promotion", `{"code":"tea10"}`, 200)
	check := func(points, spent int64) {
		t.Helper()
		var b rewards
		if err := json.Unmarshal(request(buyer, balance, "", 200).Body.Bytes(), &b); err != nil || b.Points != points || b.Spent != spent {
			t.Fatal(b, err)
		}
	}
	check(0, 0)
	const small = `{"id":6,"quantity":1}`
	with := func(body, fields string) string { return strings.Replace(body, "{", "{"+fields+",", 1) }
	request(buyer, orders, with(cart(903, small), `"promo":"TEA10"`), 422)
	request(nil, "/api/orders", with(cart(904, small), `"redeem":1`), 422)
	body := with(cart(905, `{"id":5,"quantity":3},{"id":6,"quantity":1}`), `"promo":"tea10","expected_total_cents":10890`)
	var rec receipt
	buy := func(body string) {
		t.Helper()
		if err := json.Unmarshal(request(buyer, orders, body, 200).Body.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
	}
	transition := func(from, to string, status int) {
		request(manager, "/api/admin/orders", fmt.Sprintf(`{"id":%d,"from":%q,"to":%q}`, rec.ID, from, to), status)
	}
	buy(body)
	check(0, 0)
	transition("placed", "processing", 200)
	transition("processing", "completed", 200)
	transition("processing", "completed", 409)
	check(108, 10890)
	request(manager, promos, strings.Replace(code, "true", "false", 1), 200)
	request(nil, "/api/promotion", `{"code":"TEA10"}`, 422)
	buy(body)
	request(buyer, orders, strings.Replace(body, "tea10", "OTHER", 1), 409)
	request(buyer, orders, with(cart(906, small), `"redeem":109`), 422)
	spend := with(cart(907, small), `"redeem":108,"expected_total_cents":2125`)
	request(buyer, orders, strings.Replace(spend, "2125", "2124", 1), 409)
	check(108, 10890)
	buy(spend)
	buy(spend)
	check(0, 10890)
	request(buyer, orders, with(cart(908, small), `"redeem":1`), 422)
	transition("placed", "cancelled", 200)
	transition("placed", "cancelled", 409)
	check(108, 10890)
	// Different products must still serialize redemption of the same balance.
	statuses := make(chan int, 2)
	for i, lines := range []string{small, `{"id":5,"quantity":1}`} {
		body := with(cart(920+i, lines), `"redeem":108`)
		go func() {
			r := httptest.NewRequest("POST", orders, strings.NewReader(body))
			r.AddCookie(buyer)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Shanraq-Request", "1")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			statuses <- w.Code
		}()
	}
	a, b := <-statuses, <-statuses
	if min(a, b) != 200 || max(a, b) != 422 {
		t.Fatal("parallel redemption", a, b)
	}
	check(0, 10890)
	if _, err := db.Exec("UPDATE promotions SET active=true,expires=current_date-2"); err != nil {
		t.Fatal(err)
	}
	request(nil, "/api/promotion", `{"code":"TEA10"}`, 422)
	request(buyer, orders, with(cart(909, small), `"promo":"TEA10"`), 422)
	var mismatch int
	if err := db.QueryRow(`SELECT count(*) FROM orders o WHERE total_cents <>
        (SELECT sum(quantity*cents-savings) FROM order_lines WHERE order_id=o.id)`).Scan(&mismatch); err != nil || mismatch != 0 {
		t.Fatal(mismatch, err)
	}
}
