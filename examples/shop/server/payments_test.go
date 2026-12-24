package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkPayments(t *testing.T, db *sql.DB, buyer, manager client, sku string) {
	t.Helper()
	const path = "/api/admin/payments"
	const refund = "/api/admin/refunds"
	manager.want(t, path+"?before=-1", "", 422)
	type report struct {
		More     bool
		Captured int `json:"captured_cents"`
		Refunded int `json:"refunded_cents"`
		Net      int `json:"net_cents"`
		Due      int `json:"due_cents"`
		Orders   []struct {
			ID     int
			Status string
			Events []struct{ Kind, Actor, Reason string }
		}
	}
	read := func(page string) report {
		t.Helper()
		raw := manager.want(t, path+page, "", 200)
		var v report
		if err := json.Unmarshal([]byte(raw), &v); err != nil || v.Net != v.Captured-v.Refunded || strings.Contains(raw, "destination") || strings.Contains(raw, "Test Road") {
			t.Fatal("invalid payment report", err)
		}
		return v
	}
	var id, stock int
	if err := db.QueryRow(`SELECT id FROM shanraq.tea_orders WHERE username=$1 AND status='completed' AND receipt->>'payment'='on_receipt'`, buyer.name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	readStock := func() int {
		if err := db.QueryRow("SELECT stock FROM shanraq.tea_products WHERE id=$1", sku).Scan(&stock); err != nil {
			t.Fatal(err)
		}
		return stock
	}
	before := read("")
	original := readStock()
	body := fmt.Sprintf(`{"id":%d,"reason":"returned","expected_total_cents":1649}`, id)
	manager.want(t, refund, strings.Replace(body, "returned", "unknown", 1), 422)
	manager.want(t, refund, strings.Replace(body, ":1649", ":1350", 1), 409)
	ctx := t.Context()
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- manager.call(ctx, refund, body).Code }()
	}
	for range 2 {
		if code := <-results; code != 200 {
			t.Errorf("retry status %d", code)
		}
	}
	manager.want(t, refund, strings.Replace(body, "returned", "service", 1), 409)
	after := read("")
	if after.Net != before.Net-1649 || after.Refunded != before.Refunded+1649 || after.Captured != before.Captured || after.Due != before.Due || original != readStock() {
		t.Fatal("incorrect reversal")
	}
	found := false
	for _, o := range after.Orders {
		if o.ID == id {
			found = true
			e := o.Events
			if o.Status != "refunded" || len(e) != 3 || e[0].Kind != "due" || e[1].Kind != "captured" || e[2].Kind != "refunded" || e[2].Actor != manager.name || e[2].Reason != "returned" {
				t.Fatal(o)
			}
		}
	}
	if !found {
		t.Fatal("missing refund")
	}
	page := read(fmt.Sprintf("?before=%d", id))
	if page.Net != after.Net || len(page.Orders) == 0 || page.Orders[0].ID >= id {
		t.Fatal("invalid cursor or totals")
	}
	var b rewards
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &b); err != nil || b.Spent != 1350 || b.Points != 13 {
		t.Fatal(err, b)
	}
	// Spend the remaining earned points before reversing their source order.
	var version int64
	if err := db.QueryRow("SELECT version FROM shanraq.tea_checkout").Scan(&version); err != nil {
		t.Fatal(err)
	}
	var cardID int
	if err := db.QueryRow("SELECT id FROM shanraq.tea_orders WHERE username=$1 AND status='completed'", buyer.name).Scan(&cardID); err != nil {
		t.Fatal(err)
	}
	redeemed := fmt.Sprintf(`{"checkout_version":%d,"payment":"card","request_id":"49e323ac-e759-44ab-901d-52fb90e08267","delivery":"Store pickup","redeem":13,"expected_total_cents":1187,"lines":[{"id":1,"quantity":1}]}`, version)
	var open struct{ ID int }
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/orders", redeemed, 200)), &open); err != nil {
		t.Fatal(err)
	}
	manager.want(t, refund, fmt.Sprintf(`{"id":%d,"reason":"service","expected_total_cents":1187}`, open.ID), 409)
	manager.want(t, refund, fmt.Sprintf(`{"id":%d,"reason":"service","expected_total_cents":1350}`, cardID), 200)
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &b); err != nil || b.Spent != 0 || b.Points != 0 {
		t.Fatal(err, b)
	}
	buyer.want(t, "/api/account/orders/cancel", fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, open.ID), 200)
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &b); err != nil || b.Points != 0 {
		t.Fatal(err, b)
	}
	after = read("")
	var due struct{ ID int }
	request := fmt.Sprintf(`{"checkout_version":%d,"payment":"on_receipt","request_id":"49e323ac-e759-44ab-901d-52fb90e08266","delivery":"Store pickup","expected_total_cents":1200,"lines":[{"id":1,"quantity":1}]}`, version)
	if err := json.Unmarshal([]byte(manager.want(t, "/api/account/orders", request, 200)), &due); err != nil {
		t.Fatal(err)
	}
	if read("").Due != after.Due+1200 {
		t.Fatal("missing amount due")
	}
	manager.want(t, refund, fmt.Sprintf(`{"id":%d,"reason":"service","expected_total_cents":1200}`, due.ID), 409)
	manager.want(t, "/api/account/orders/cancel", fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, due.ID), 200)
	last := read("")
	if last.Due != after.Due || last.Net != after.Net || last.Refunded != after.Refunded || len(last.Orders[0].Events) != 2 || last.Orders[0].Events[1].Kind != "void" {
		t.Fatal("unpaid cancellation moved money")
	}
	// The cursor is exclusive. Exactly twenty remaining orders must not show an empty next page.
	var boundary int
	if err := db.QueryRow("SELECT order_id FROM shanraq.tea_payment_events GROUP BY order_id ORDER BY order_id OFFSET 20 LIMIT 1").Scan(&boundary); err == sql.ErrNoRows {
		for i := 0; i < 20; i++ {
			next := strings.Replace(request, "52fb90e08266", fmt.Sprintf("52fb90e084%02d", i), 1)
			if err := json.Unmarshal([]byte(manager.want(t, "/api/account/orders", next, 200)), &due); err != nil {
				t.Fatal(err)
			}
			manager.want(t, "/api/account/orders/cancel", fmt.Sprintf(`{"id":%d,"from":"placed","to":"cancelled"}`, due.ID), 200)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT DISTINCT order_id FROM shanraq.tea_payment_events ORDER BY order_id OFFSET 20 LIMIT 1").Scan(&boundary); err != nil {
		t.Fatal(err)
	}
	first := read("")
	exact := read(fmt.Sprintf("?before=%d", boundary))
	if !first.More || len(first.Orders) != 20 || exact.More || len(exact.Orders) != 20 || exact.Net != first.Net {
		t.Fatal("incorrect payment page boundary")
	}

}
