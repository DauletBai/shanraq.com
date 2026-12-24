package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

type client struct {
	handler      web.Handler
	name, cookie string
}

func (c client) call(ctx context.Context, path, body string) *web.Response {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	u, _ := url.Parse("https://localhost:18443" + path)
	r := web.RequestForTest(ctx, method, u, []byte(body))
	r.Header.Set("Origin", "https://localhost:18443")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Shanraq-Request", "1")
	r.Header.Set("X-Shop-Account", c.name)
	r.Header.Set("Cookie", c.cookie)
	w := web.NewResponse("shop-test")
	c.handler(w, r)
	return w
}

func (c client) want(t *testing.T, path, body string, want int) string {
	t.Helper()
	w := c.call(t.Context(), path, body)
	if w.Code != want {
		t.Fatalf("%s: got %d, want %d, %s", path, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

func TestSessionRequired(t *testing.T) {
	h, err := routes(new(sql.DB))
	if err != nil {
		t.Fatal(err)
	}
	c := client{handler: h}
	for _, path := range []string{"/api/account/cart", "/api/account/orders", "/api/account/profile", "/api/account/rewards", "/api/admin/customers"} {
		c.want(t, path, "", 401)
	}
	for _, path := range []string{"/api/account/cart", "/api/account/orders", "/api/account/profile", "/api/account/orders/cancel", "/api/admin/customers"} {
		c.want(t, path, "{}", 401)
	}
}

func TestPostgresCustomers(t *testing.T) {
	dsn := os.Getenv("SHOP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SHOP_TEST_DATABASE_URL for a disposable database ending in _test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var dbname string
	if err = db.QueryRow("SELECT current_database()").Scan(&dbname); err != nil || !strings.HasSuffix(dbname, "_test") {
		t.Fatal("use a dedicated database ending in _test", err)
	}
	ctx := t.Context()
	for range 2 {
		if err = migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	h, err := routes(db)
	if err != nil {
		t.Fatal(err)
	}
	signup := func() client {
		c := client{handler: h, name: strings.ToLower(rand.Text())}
		data := fmt.Sprintf(`{"username":"%s","password":"fictional test passphrase"}`, c.name)
		c.want(t, "/auth/register", data, 201)
		w := c.call(ctx, "/auth/login", data)
		if w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
		c.cookie, _, _ = strings.Cut(w.Header().Get("Set-Cookie"), ";")
		return c
	}
	a, b := signup(), signup()
	const profile = "/api/account/profile"
	const orders = "/api/account/orders"
	stale := a
	stale.name = b.name
	stale.want(t, profile, `{"action":"favorite","id":1}`, 403)
	a.want(t, profile, `{"action":"favorite","id":1}`, 200)
	a.want(t, profile, `{"action":"favorite","id":4}`, 422)
	a.want(t, profile, `{"action":"review","id":1,"stars":6,"text":"Test"}`, 422)
	a.want(t, profile, `{"action":"review","id":1,"stars":5,"text":"Great"}`, 200)
	a.want(t, profile, `{"action":"review","id":1,"stars":4,"text":"Nice"}`, 200)
	value := a.want(t, profile, `{"action":"address","label":"Home","address":"Tea Road"}`, 200)
	var data struct {
		Addresses []update
		Favorites []int
		Reviews   []update
	}
	if err = json.Unmarshal([]byte(value), &data); err != nil || len(data.Addresses) != 1 || len(data.Favorites) != 1 || len(data.Reviews) != 1 || data.Reviews[0].Text != "Nice" {
		t.Fatal(value, err)
	}
	if got := b.want(t, profile, "", 200); strings.Contains(got, "Tea Road") || strings.Contains(got, "Nice") || strings.Contains(got, "[1]") {
		t.Fatal(got)
	}
	id := data.Addresses[0].ID
	remove := fmt.Sprintf(`{"action":"delete-address","id":%d}`, id)
	b.want(t, profile, remove, 422)
	var version int64
	if err := db.QueryRow("SELECT version FROM shanraq.tea_checkout").Scan(&version); err != nil {
		t.Fatal(err)
	}
	order := fmt.Sprintf(`{"checkout_version":%d,"payment":"card","request_id":"49e323ac-e759-44ab-901d-52fb90e08221","address_id":%d,"delivery":"Demo delivery","promo":"TEA10","expected_total_cents":1530,"lines":[{"id":1,"quantity":1}]}`, version, id)
	b.want(t, orders, order, 422)
	stock := func() int {
		var n int
		if err := db.QueryRow("SELECT stock FROM shanraq.tea_products WHERE id=1").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	start := stock()
	const cartPath = "/api/account/cart"
	checkCart := func(c client, version int64, lines ...item) {
		t.Helper()
		var got basket
		raw := c.want(t, cartPath, "", 200)
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Version != version || got.Lines == nil || !slices.Equal(got.Lines, lines) {
			t.Fatal(raw, err)
		}
	}
	const save = `{"version":0,"lines":[{"id":1,"quantity":1}]}`
	stale.want(t, cartPath, save, 403)
	for _, body := range []string{`{}`, `{"version":0,"lines":null}`, `{"lines":[{"id":1,"quantity":0}]}`, `{"lines":[{"id":1,"quantity":21}]}`, `{"lines":[{"id":1,"quantity":1},{"id":1,"quantity":1}]}`, `{"lines":[{"id":1,"quantity":1,"cents":1}]}`} {
		a.want(t, cartPath, body, 422)
	}
	a.want(t, cartPath, `{"version":0,"lines":[{"id":999999,"quantity":1}]}`, 409)
	checkCart(a, 0)
	writes := make(chan int, 2)
	for range 2 {
		go func() { writes <- a.call(ctx, cartPath, save).Code }()
	}
	codes := []int{<-writes, <-writes}
	slices.Sort(codes)
	if codes[0] != 200 || codes[1] != 409 {
		t.Fatal(codes)
	}
	checkCart(a, 1, item{1, 1})
	checkCart(b, 0)
	order = `{"cart_version":1,` + order[1:]
	a.want(t, orders, strings.Replace(order, `"cart_version":1`, `"cart_version":0`, 1), 409)
	if got := a.want(t, orders, strings.Replace(order, `"quantity":1`, `"quantity":2`, 1), 409); !strings.Contains(got, "cart_changed") {
		t.Fatal(got)
	}

	a.want(t, orders, strings.Replace(order, `"card"`, `"decline"`, 1), 422)
	a.want(t, orders, strings.Replace(order, `"card"`, `"bank"`, 1), 422)
	a.want(t, orders, strings.Replace(order, `"card"`, `"card","shipping_cents":0`, 1), 422)
	a.want(t, orders, strings.Replace(order, "1530", "1", 1), 409)
	a.want(t, orders, strings.Replace(order, `"quantity":1}`, `"quantity":1},{"id":3,"quantity":20}`, 1), 409)
	if stock() != start {
		t.Fatal("failed order changed stock")
	}
	checkCart(a, 1, item{1, 1})
	responses := make(chan *web.Response, 4)
	for range cap(responses) {
		go func() { responses <- a.call(ctx, orders, order) }()
	}
	var receipt string
	for range cap(responses) {
		w := <-responses
		if w.Code != 200 || receipt != "" && receipt != w.Body.String() {
			t.Fatal(w.Code, w.Body.String())
		}
		receipt = w.Body.String()
	}
	checkCart(a, 2)
	a.want(t, cartPath, save, 409)
	a.want(t, cartPath, `{"version":2,"lines":[{"id":4,"quantity":1}]}`, 200)
	a.want(t, orders, order, 200)
	checkCart(a, 3, item{4, 1})
	a.want(t, cartPath, `{"version":3,"lines":[]}`, 200)
	checkCart(a, 4)
	if stock() != start-1 {
		t.Fatal("duplicate stock debit")
	}
	a.want(t, orders, strings.Replace(order, "1530", "1000", 1), 409)
	a.want(t, profile, remove, 200)
	a.want(t, orders, order, 200)
	if got := b.want(t, orders, "", 200); got != "[]" {
		t.Fatal(got)
	}
	var history []struct {
		ID          int
		Destination string
	}
	if err = json.Unmarshal([]byte(a.want(t, orders, "", 200)), &history); err != nil || len(history) != 1 || history[0].Destination != "Tea Road" {
		t.Fatal(err, history)
	}
	cancel := fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, history[0].ID)
	b.want(t, orders+"/cancel", cancel, 409)
	a.want(t, orders+"/cancel", cancel, 200)
	if got := a.want(t, orders, order, 200); !strings.Contains(got, `"refunded"`) {
		t.Fatal("missing simulated refund on retry", got)
	}
	a.want(t, orders+"/cancel", cancel, 409)
	if stock() != start {
		t.Fatal("stock not restored exactly once")
	}
	a.want(t, profile, `{"action":"delete-review","id":1}`, 200)
	a.want(t, profile, `{"action":"unfavorite","id":1}`, 200)
	if a.want(t, profile, "", 200) != b.want(t, profile, "", 200) {
		t.Fatal("profile cleanup failed")
	}
	checkManager(t, db, a, b)
}
