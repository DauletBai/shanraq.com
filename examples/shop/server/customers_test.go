package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkCustomers(t *testing.T, buyer, manager client, sku string) {
	t.Helper()
	const path = "/api/admin/customers"
	manager.want(t, path+"?segment=unknown", "", 422)
	type customer struct {
		Username                            string
		Completed, Spent, Personal, Version int
	}
	find := func(segment string, want int) customer {
		t.Helper()
		var page struct {
			Total, Buyers, Repeat int
			Rows                  []customer
		}
		body := manager.want(t, path+"?q="+strings.ToUpper(buyer.name)+"&segment="+segment, "", 200)
		if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Rows) != want || page.Total < 2 || page.Buyers < 1 || page.Repeat < 1 || strings.Contains(body, "password") || strings.Contains(body, "destination") {
			t.Fatal(err, body)
		}
		if want == 0 {
			return customer{}
		}
		return page.Rows[0]
	}
	if got := find("repeat", 1); got != (customer{Username: buyer.name, Completed: 2, Spent: 2700}) {
		t.Fatal(got)
	}
	find("new", 0)
	find("once", 0)
	find("personal", 0)
	history := manager.want(t, "/api/admin/orders?customer="+buyer.name, "", 200)
	if history != buyer.want(t, "/api/account/orders", "", 200) || manager.want(t, "/api/account/orders?customer="+buyer.name, "", 200) != "[]" {
		t.Fatal("customer history scope")
	}
	save := func(percent, version, status int) {
		t.Helper()
		manager.want(t, path, fmt.Sprintf(`{"username":%q,"personal":%d,"version":%d}`, buyer.name, percent, version), status)
	}
	save(-1, 0, 422)
	save(51, 0, 422)
	manager.want(t, path, `{"username":"","version":0,"personal":10}`, 422)
	save(20, 0, 200)
	save(5, 0, 409)
	if got := find("personal", 1); got.Personal != 20 || got.Version != 1 {
		t.Fatal(got)
	}
	var b rewards
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &b); err != nil || b.Personal != 20 {
		t.Fatal(err, b)
	}
	var c checkoutSettings
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/checkout", "", 200)), &c); err != nil {
		t.Fatal(err)
	}
	const orders = "/api/account/orders"
	place := func(suffix, total, status int) string {
		t.Helper()
		body := fmt.Sprintf(`{"checkout_version":%d,"payment":"card","request_id":"49e323ac-e759-44ab-901d-52fb90e0823%d","delivery":"Store pickup","expected_total_cents":%d,"promo":"TEA10","lines":[{"id":%s,"quantity":1}]}`, c.Version, suffix, total, sku)
		return buyer.want(t, orders, body, status)
	}
	if !strings.Contains(place(1, 1350, 409), "price_changed") {
		t.Fatal("accepted stale price")
	}
	prior := place(1, 1200, 200)
	save(5, 1, 200)
	if prior != place(1, 1200, 200) {
		t.Fatal("repriced receipt")
	}
	place(2, 1350, 200)
	save(0, 1, 409)
	save(0, 2, 200)
	save(50, 0, 409)
	find("personal", 0)
	if got := find("repeat", 1); got.Personal != 0 || got.Version != 3 || got.Spent != 2700 || got.Completed != 2 {
		t.Fatal(got)
	}
}

func checkDirectory(t *testing.T, db *sql.DB, manager client) {
	t.Helper()
	prefix := manager.name + "-customer-"
	if _, err := db.ExecContext(t.Context(), `INSERT INTO shanraq.accounts(username,password_hash,disabled)
 SELECT $1::text||i,'test',i=31 FROM generate_series(10,31) AS i`, prefix); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/customers"
	query := path + "?segment=new&q=" + prefix
	var page struct {
		More bool
		Rows []struct{ Username string }
	}
	for i := 0; i < 2; i++ {
		body := manager.want(t, query, "", 200)
		if err := json.Unmarshal([]byte(body), &page); err != nil || page.More != (i == 0) || len(page.Rows) != min(20, 21-i*20) {
			t.Fatal(err, body)
		}
		for j, row := range page.Rows {
			if row.Username != fmt.Sprintf("%s%d", prefix, 10+i*20+j) {
				t.Fatal(row)
			}
		}
		query += "&after=" + page.Rows[len(page.Rows)-1].Username
	}
	for _, suffix := range []string{"31", "32"} {
		manager.want(t, path, fmt.Sprintf(`{"username":%q,"version":0,"personal":10}`, prefix+suffix), 422)
	}
}
