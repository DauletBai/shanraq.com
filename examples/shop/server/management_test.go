package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkManager(t *testing.T, db *sql.DB, buyer, manager client) {
	t.Helper()
	const admin = "/api/admin/"
	for _, path := range []string{"payments", "customers", "orders", "inventory", "products", "promotions", "sales?days=7", "documents", "owner.txt", "privacy.txt", "terms.txt"} {
		buyer.want(t, admin+path, "", 403)
	}
	for _, path := range []string{"refunds", "customers", "orders", "inventory", "products", "promotions", "documents", "storefront", "checkout", "catalog"} {
		buyer.want(t, admin+path, "{}", 403)
	}
	if err := setAdmin(t.Context(), db, manager.name, true); err != nil {
		t.Fatal(err)
	}
	manager.want(t, admin+"documents", "", 401)
	w := manager.call(t.Context(), "/auth/login", fmt.Sprintf(`{"username":"%s","password":"fictional test passphrase"}`, manager.name))
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	manager.cookie, _, _ = strings.Cut(w.Header().Get("Set-Cookie"), ";")
	for _, path := range []string{"owner.txt", "privacy.txt", "terms.txt"} {
		if len(manager.want(t, admin+path, "", 200)) == 0 {
			t.Fatal("empty guide or template", path)
		}
	}
	checkPolicies(t, manager, client{handler: buyer.handler})

	manager.want(t, admin+"storefront", `{"name":"Test","headline":"Tea","intro":"Shop","currency":"USD","accent":"red","icon":"dGVzdA==","version":1}`, 422)
	id := strings.TrimSpace(manager.want(t, admin+"products", `{"name":"Test","variant":"100 g","category":"Other","origin":"Test","cents":1500,"stock":3}`, 200))
	adjust := fmt.Sprintf(`{"id":%s,"version":1,"stock":5,"low_stock":2}`, id)
	manager.want(t, admin+"inventory", adjust, 200)
	manager.want(t, admin+"inventory", adjust, 409)
	manager.want(t, admin+"inventory", "", 200)

	const orders = "/api/account/orders"
	var version int64
	if err := db.QueryRow("SELECT version FROM shanraq.tea_checkout").Scan(&version); err != nil {
		t.Fatal(err)
	}
	place := func(suffix int, redeem int) int64 {
		body := fmt.Sprintf(`{"checkout_version":%d,"payment":"card","request_id":"49e323ac-e759-44ab-901d-52fb90e0822%d","delivery":"Store pickup","expected_total_cents":%d,"promo":"TEA10","redeem":%d,"lines":[{"id":%s,"quantity":1}]}`, version, suffix, 1350-redeem, redeem, id)
		var order struct{ ID int64 }
		if err := json.Unmarshal([]byte(buyer.want(t, orders, body, 200)), &order); err != nil || order.ID == 0 {
			t.Fatal(err)
		}
		return order.ID
	}
	order := place(2, 0)
	transition := func(from, to string) string { return fmt.Sprintf(`{"id":%d,"from":"%s","to":"%s"}`, order, from, to) }
	if !strings.Contains(manager.want(t, admin+"orders", "", 200), buyer.name) || manager.want(t, orders, "", 200) != "[]" {
		t.Fatal("incorrect order visibility")
	}
	manager.want(t, admin+"orders", transition("placed", "completed"), 422)
	manager.want(t, admin+"orders", transition("placed", "processing"), 200)
	buyer.want(t, orders+"/cancel", transition("placed", "cancelled"), 409)
	manager.want(t, admin+"orders", transition("processing", "completed"), 200)
	manager.want(t, admin+"orders", transition("processing", "completed"), 409)
	manager.want(t, admin+"sales?days=7", "", 200)
	manager.want(t, admin+"sales?days=8", "", 422)
	checkPoints := func(points int) {
		var got rewards
		if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &got); err != nil || got != (rewards{Spent: 1350, Points: points}) {
			t.Fatal(err, got)
		}
	}
	checkPoints(13)
	order = place(3, 13)
	checkPoints(0)
	manager.want(t, admin+"orders", transition("placed", "processing"), 200)
	manager.want(t, admin+"orders", transition("processing", "cancelled"), 200)
	manager.want(t, admin+"orders", transition("processing", "cancelled"), 409)
	checkPoints(13)
	var stock int
	if err := db.QueryRow("SELECT stock FROM shanraq.tea_products WHERE id=$1", id).Scan(&stock); err != nil || stock != 4 {
		t.Fatal(err, stock)
	}
	checkCheckout(t, buyer, manager, id, version)
	checkCustomers(t, buyer, manager, id)
	checkCatalog(t, db, manager, id)
	checkDirectory(t, db, manager)
	checkPayments(t, db, buyer, manager, id)
	if err := setAdmin(t.Context(), db, manager.name, false); err != nil {
		t.Fatal(err)
	}
	manager.want(t, admin+"orders", "", 401)
}

func checkPolicies(t *testing.T, manager, guest client) {
	t.Helper()
	const path = "/api/admin/documents"
	guest.want(t, path, "", 401)
	var docs map[string]struct{ Version int64 }
	if err := json.Unmarshal([]byte(manager.want(t, path, "", 200)), &docs); err != nil || len(docs) != 2 {
		t.Fatal(err)
	}
	for kind, doc := range docs {
		version := doc.Version
		edit := func(action, body string, status int) {
			manager.want(t, path, fmt.Sprintf(`{"kind":%q,"action":%q,"version":%d,"text":%q}`, kind, action, version, body), status)
			if status == 200 {
				version++
			}
		}
		check := func(public bool) {
			storefront := guest.want(t, "/api/storefront", "", 200)
			if strings.Contains(storefront, "private text") || strings.Contains(storefront, "reviewed text") != public {
				t.Fatal("incorrect policy visibility", storefront)
			}
		}
		edit("save", "[private text]", 200)
		check(false)
		edit("publish", "[private text]", 422)
		edit("publish", "reviewed text", 409)
		edit("save", "reviewed text", 200)
		version--
		edit("save", "stale copy", 409)
		version++
		edit("publish", "reviewed text", 200)
		edit("save", "private text", 200)
		check(true)
		edit("withdraw", "", 200)
		check(false)
	}
}
