package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestFlatRate(t *testing.T) {
	fee, limit := 450, 3500
	c := checkoutSettings{Delivery: true, Fee: &fee, FreeFrom: &limit, Days: 3}
	for _, tc := range []struct{ subtotal, want int }{{3499, 450}, {3500, 0}, {3501, 0}} {
		q, err := (flatRate{}).Quote(c, "Demo delivery", tc.subtotal)
		if err != nil || q.Fee != tc.want || q.Days != 3 {
			t.Fatal(q, err)
		}
	}
	limit = 0
	if q, _ := (flatRate{}).Quote(c, "Demo delivery", 4500); q.Fee != 450 {
		t.Fatal(q)
	}
	if _, err := (flatRate{}).Quote(c, "Store pickup", 4500); err == nil {
		t.Fatal("pickup disabled")
	}
}

func checkCheckout(t *testing.T, buyer, manager client, sku string, version int64) {
	t.Helper()
	const settings = "/api/admin/checkout"
	const orders = "/api/account/orders"
	config := buyer.want(t, "/api/checkout", "", 200)
	var c checkoutSettings
	if err := json.Unmarshal([]byte(config), &c); err != nil || !c.valid() {
		t.Fatal(config, err)
	}
	c.Pickup = false
	c.Card = false
	*c.Fee = 299
	*c.FreeFrom = 1500
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	manager.want(t, settings, strings.Replace(string(raw), `"delivery":true`, `"delivery":false`, 1), 422)
	manager.want(t, settings, strings.Replace(string(raw), `"on_receipt":true`, `"on_receipt":false`, 1), 422)
	request := func(v int64, payment string, addr int, total int) string {
		method := "Demo delivery"
		if addr == 0 {
			method = "Store pickup"
		}
		return fmt.Sprintf(`{"checkout_version":%d,"payment":%q,"request_id":"49e323ac-e759-44ab-901d-52fb90e08227","delivery":%q,"address_id":%d,"expected_total_cents":%d,"promo":"TEA10","lines":[{"id":%s,"quantity":1}]}`, v, payment, method, addr, total, sku)
	}
	if got := buyer.want(t, orders, request(version, "decline", 0, 1350), 422); !strings.Contains(got, "payment_declined") {
		t.Fatal(got)
	}
	manager.want(t, settings, string(raw), 200)
	manager.want(t, settings, string(raw), 409)
	// Restore the defaults for repeated integration runs.
	defer func() {
		var original checkoutSettings
		if err := json.Unmarshal([]byte(config), &original); err != nil {
			t.Fatal(err)
		}
		original.Version = version + 2
		b, _ := json.Marshal(original)
		manager.want(t, settings, string(b), 200)
	}()
	buyer.want(t, orders, request(version, "card", 0, 1350), 409)
	buyer.want(t, orders, request(version+1, "on_receipt", 0, 1350), 422)
	var profile struct{ Addresses []update }
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/profile", `{"action":"address","label":"Office","address":"Test Road"}`, 200)), &profile); err != nil || len(profile.Addresses) != 1 {
		t.Fatal(err)
	}
	address := int(profile.Addresses[0].ID)
	buyer.want(t, orders, request(version+1, "card", address, 1649), 422)
	buyer.want(t, orders, request(version+1, "on_receipt", address, 1350), 409)
	type report struct {
		Shipping int `json:"shipping_cents"`
	}
	readShipping := func() int {
		var r report
		if err := json.Unmarshal([]byte(manager.want(t, "/api/admin/sales?days=7", "", 200)), &r); err != nil {
			t.Fatal(err)
		}
		return r.Shipping
	}
	before := readShipping()
	body := request(version+1, "on_receipt", address, 1649)
	result := buyer.want(t, orders, body, 200)
	var rec struct {
		ID     int
		Fee    int    `json:"shipping_cents"`
		Status string `json:"payment_status"`
	}
	if err := json.Unmarshal([]byte(result), &rec); err != nil || rec.Fee != 299 || rec.Status != "due" {
		t.Fatal(result, err)
	}
	c.Version++
	*c.Fee = 899
	raw, _ = json.Marshal(c)
	manager.want(t, settings, string(raw), 200)
	if readShipping() != before {
		t.Fatal("counted shipping before completion")
	}
	if buyer.want(t, orders, body, 200) != result {
		t.Fatal("retry repriced order")
	}
	for _, pair := range [][2]string{{"placed", "processing"}, {"processing", "completed"}} {
		manager.want(t, "/api/admin/orders", fmt.Sprintf(`{"id":%d,"from":%q,"to":%q}`, rec.ID, pair[0], pair[1]), 200)
	}
	if got := buyer.want(t, orders, body, 200); !strings.Contains(strings.ReplaceAll(got, " ", ""), `"payment_status":"paid"`) {
		t.Fatal(got)
	}
	var r rewards
	if err := json.Unmarshal([]byte(buyer.want(t, "/api/account/rewards", "", 200)), &r); err != nil || r.Spent != 2700 || r.Points != 26 {
		t.Fatal(r, err)
	}
	if delta := readShipping() - before; delta != 299 {
		t.Fatal("unexpected increase in delivery fees", delta)
	}
}
