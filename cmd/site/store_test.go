package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"shanraq.com"
)

func TestStoreRequest(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SITE_STORE_DIR", dir)
	p := listing{SKU: "go-guide", Kind: "book", State: "available", Offer: rand.Text(), Title: "Go <guide>", Description: "Test", KZT: 139905}
	publish := func() {
		raw, _ := json.Marshal(map[string]any{"Version": 1, "Products": []listing{p}})
		if err := os.WriteFile(filepath.Join(dir, "catalog.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	h := routes(t.Context(), new(shanraq.Mux))
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/store", nil))
		return w
	}
	w := get()
	body := w.Body.String()
	token := regexp.MustCompile(`name="token" value="([A-Z2-7]+)"`).FindStringSubmatch(body)
	if w.Code != 200 || len(token) != 2 || !strings.Contains(body, "Go &lt;guide&gt;") || !strings.Contains(body, "KZT 1399.05") || strings.Contains(body, "value=\"USD\"") || w.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("listing: HTTP %d", w.Code)
	}
	form := url.Values{"token": {token[1]}, "offer": {p.Offer}, "email": {"buyer@example.com"}, "currency": {"KZT"}, "consent": {"yes"}}
	send := func(origin string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://example.com/store", strings.NewReader(form.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || want == 200 && !strings.Contains(w.Body.String(), "Review order") {
			t.Fatalf("got %d, want %d", w.Code, want)
		}
		return w.Body.String()
	}
	const origin = "http://example.com"
	send("http://other.test", 403)
	form.Set("amount", "1")
	send(origin, 400)
	form.Del("amount")
	form.Set("currency", "USD")
	send(origin, 409)
	form.Set("currency", "KZT")
	ticket := readTicket(t, send(origin, 200))
	if _, err := os.Stat(filepath.Join(dir, "inbox.json")); !os.IsNotExist(err) {
		t.Fatal("review created an order")
	}
	confirm := func(ticket string, want int) {
		body := checkoutPost(t, h, origin, "/store/confirm", url.Values{"ticket": {ticket}}, want)
		if want == 200 && (!strings.Contains(body, "Order received") || strings.Contains(body, "Open Kaspi Pay")) {
			t.Fatal("unconfigured provider")
		}
	}
	confirm(ticket+"x", 409)
	confirm(ticket, 200)
	confirm(ticket, 200)
	raw, err := os.ReadFile(filepath.Join(dir, "inbox.json"))
	var rows []storeRequest
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0].Minor != 139905 || rows[0].Offer != p.Offer {
		t.Fatal("request was not persisted exactly once")
	}
	p.Offer = rand.Text()
	publish()
	confirm(ticket, 409)
	send(origin, 409)
	p.State = "draft"
	publish()
	if get().Code != 503 {
		t.Fatal("accepted a private listing")
	}
}
func TestStoreListingPolicy(t *testing.T) {
	p := listing{SKU: "go-dmk", Title: "Book", Description: "Test", Kind: "book", State: "external", Link: "https://example.org/book"}
	if !p.valid() {
		t.Fatal("publisher")
	}
	for _, link := range []string{"http://example.org", "javascript:void(0)", "https://user@example.org"} {
		p.Link = link
		if p.valid() {
			t.Fatal("unsafe publisher link")
		}
	}
	p.State, p.Offer, p.USD = "available", rand.Text(), 500
	if p.valid() {
		t.Fatal("cannot sell the publisher's book directly")
	}
	p.SKU, p.Kind = "studio-developer", "software"
	if p.valid() {
		t.Fatal("missing update coverage")
	}
}
