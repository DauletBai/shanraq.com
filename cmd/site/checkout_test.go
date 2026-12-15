package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/api"
)

func readTicket(t *testing.T, html string) string {
	t.Helper()
	match := regexp.MustCompile(`name="ticket" value="([a-zA-Z0-9_-]+)"`).FindStringSubmatch(html)
	if len(match) != 2 {
		t.Fatal("missing checkout ticket")
	}
	return match[1]
}
func checkoutPost(t *testing.T, h http.Handler, origin, path string, form url.Values, status int) string {
	t.Helper()
	r := httptest.NewRequest("POST", origin+path, strings.NewReader(form.Encode()))
	r.RemoteAddr = "127.0.0.1:32000"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: got %d, expected %d", path, w.Code, status)
	}
	return w.Body.String()
}
func TestCheckoutSettings(t *testing.T) {
	t.Setenv("SITE_CHECKOUT_SANDBOX", "0")
	t.Setenv("SITE_STORE_DIR", t.TempDir())
	for _, s := range []string{"http://pay.kaspi.kz/pay/abc", "https://pay.kaspi.kz.example.com/pay/abc", "https://pay.kaspi.kz/pay/abc?amount=0", "https://pay.kaspi.kz@invalid.test/pay/abc"} {
		t.Setenv("SITE_KASPI_URL", s)
		if _, err := checkoutSettings(true); err == nil {
			t.Fatal("unsafe merchant URL")
		}
	}
	t.Setenv("SITE_KASPI_URL", "https://pay.kaspi.kz/pay/ExampleOnly")
	if _, err := checkoutSettings(false); err == nil {
		t.Fatal("real payment link in development")
	}
	t.Setenv("SITE_CHECKOUT_SANDBOX", "1")
	if _, err := checkoutSettings(true); err == nil {
		t.Fatal("production sandbox")
	}
}
func TestCheckoutSandboxIsolation(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	t.Setenv("SITE_CHECKOUT_SANDBOX", "1")
	t.Setenv("SITE_KASPI_URL", "")
	t.Setenv("SITE_STORE_DIR", dir)
	h := routes(t.Context(), new(shanraq.Mux))
	const origin = "http://127.0.0.1:8080"
	const path = "/store/sandbox"
	for _, outcome := range []string{"approved", "declined", "cancelled"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", origin+path+"?currency=USD", nil)
		r.RemoteAddr = "127.0.0.1:32000"
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), "USD 2.50") {
			t.Fatal("sample currency")
		}
		ticket := readTicket(t, w.Body.String())
		checkoutPost(t, h, origin, "/store/confirm", url.Values{"ticket": {ticket}}, 409)
		body := checkoutPost(t, h, origin, path, url.Values{"ticket": {ticket}, "outcome": {outcome}}, 200)
		if !strings.Contains(body, "Payment "+outcome) || strings.Contains(body, "pay.kaspi.kz") {
			t.Fatal(outcome)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("sandbox wrote data")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", origin+path, nil))
	if w.Code != 404 {
		t.Fatal("non-local sandbox")
	}
}
func TestMerchantCheckout(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	const link = "https://pay.kaspi.kz/pay/ExampleOnly"
	t.Setenv("SITE_KASPI_URL", link)
	t.Setenv("SITE_CHECKOUT_SANDBOX", "0")
	t.Setenv("SITE_STORE_DIR", dir)
	item := listing{SKU: "guide", Kind: "book", Title: "Book", Description: "Guide", Offer: rand.Text(), KZT: 250000, USD: 1900, State: "available"}
	data, _ := json.Marshal(map[string]any{"Version": 1, "Products": []listing{item}})
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	mux := new(shanraq.Mux)
	h := siteHandler(t.Context(), mux, api.New(mux, "Tea API", "v1"), true)
	const origin = "https://shanraq.com"
	for _, currency := range []string{"KZT", "USD"} {
		form := url.Values{"token": {rand.Text()}, "offer": {item.Offer}, "email": {"test@example.org"}, "currency": {currency}, "consent": {"yes"}}
		body := checkoutPost(t, h, origin, "/store", form, 200)
		if strings.Contains(body, link) {
			t.Fatal("payment link before persistence")
		}
		ticket := readTicket(t, body)
		checkoutPost(t, h, origin, "/store/confirm", url.Values{"ticket": {ticket}, "paid": {"true"}}, 409)
		body = checkoutPost(t, h, origin, "/store/confirm", url.Values{"ticket": {ticket}}, 200)
		if strings.Contains(body, link) != (currency == "KZT") || !strings.Contains(body, "Awaiting payment") {
			t.Fatal(currency)
		}
	}
	cfg, _ := checkoutSettings(true)
	start := time.Now().UTC()
	ticket := cfg.sign(review{Request: storeRequest{ID: rand.Text(), Created: start}})
	if _, ok := cfg.verify(ticket, false, start.Add(15*time.Minute)); ok {
		t.Fatal("expired ticket")
	}
}
