package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"shanraq.com/ratelimit"
)

// The payment link belongs to the merchant, never to a catalog or request.
var kaspiLink = regexp.MustCompile(`^https://pay\.kaspi\.kz/pay/[a-zA-Z0-9_-]{1,128}$`)

type checkoutConfig struct {
	kaspi   string
	sandbox bool
	key     [32]byte
}

func checkoutSettings(production bool) (checkoutConfig, error) {
	cfg := checkoutConfig{kaspi: os.Getenv("SITE_KASPI_URL")}
	if cfg.kaspi != "" && (!kaspiLink.MatchString(cfg.kaspi) || !production || os.Getenv("SITE_STORE_DIR") == "") {
		return cfg, errors.New("SITE_KASPI_URL requires a Kaspi Pay merchant link, production mode and SITE_STORE_DIR")
	}
	switch os.Getenv("SITE_CHECKOUT_SANDBOX") {
	case "", "0":
	case "1":
		if production {
			return cfg, errors.New("checkout sandbox requires development mode")
		}
		cfg.sandbox = true
	default:
		return cfg, errors.New("SITE_CHECKOUT_SANDBOX must be 0 or 1")
	}
	rand.Read(cfg.key[:])
	return cfg, nil
}

type checkout struct {
	Product, Total, Email, Code, Method, Through, Ticket, Stage, Link, Currency string
	Sandbox, Kaspi                                                              bool
}

// A signed, short-lived review binds confirmation to exactly what was shown.
// The signature only protects the quote. It is never evidence of payment.
type review struct {
	Request          storeRequest
	Product, Through string
	Sandbox          bool
}

func (c checkoutConfig) mac(domain string, raw []byte) []byte {
	m := hmac.New(sha256.New, c.key[:])
	m.Write([]byte(domain + "\n"))
	m.Write(raw)
	return m.Sum(nil)
}
func (c checkoutConfig) sign(r review) string {
	raw, _ := json.Marshal(r)
	return base64.RawURLEncoding.EncodeToString(append(raw, c.mac("review-v1", raw)...))
}
func (c checkoutConfig) verify(ticket string, sandbox bool, now time.Time) (review, bool) {
	var r review
	data, err := base64.RawURLEncoding.Strict().DecodeString(ticket)
	if err != nil || len(data) <= sha256.Size {
		return r, false
	}
	raw := data[:len(data)-sha256.Size]
	if !hmac.Equal(data[len(raw):], c.mac("review-v1", raw)) || json.Unmarshal(raw, &r) != nil || r.Sandbox != sandbox {
		return r, false
	}
	return r, storeID.MatchString(r.Request.ID) && !now.Before(r.Request.Created) && now.Before(r.Request.Created.Add(15*time.Minute))
}

func (c checkoutConfig) summary(r review, stage string) checkout {
	in := r.Request
	out := checkout{Stage: stage, Product: r.Product, Through: r.Through, Email: in.Email, Currency: in.Currency, Code: "SR-" + in.ID[:16], Sandbox: r.Sandbox, Total: fmt.Sprintf("%s %d.%02d", in.Currency, in.Minor/100, in.Minor%100), Method: "Payment arranged by email"}
	switch {
	case r.Sandbox:
		out.Method = "Simulated payment"
		out.Code = "TEST-" + in.ID[:10]
	case c.kaspi != "" && in.Currency == "KZT":
		out.Kaspi = true
		out.Method = "Kaspi Pay · manual verification"
		if stage == "pending" {
			out.Link = c.kaspi
		}
	}
	if stage == "review" {
		out.Ticket = c.sign(r)
	}
	return out
}
func parseOffer(products []listing, offer, currency string) (listing, int64) {
	for _, p := range products {
		if p.Offer == offer && p.State == "available" {
			switch currency {
			case "KZT":
				return p, p.KZT
			case "USD":
				return p, p.USD
			}
		}
	}
	return listing{}, 0
}

func (s *storefront) review(form url.Values, products []listing, now time.Time) (review, int) {
	var r review
	for _, name := range []string{"email", "consent", "offer", "currency", "token"} {
		if len(form[name]) != 1 || len(form) != 5 {
			return r, 400
		}
	}
	email := strings.TrimSpace(form.Get("email"))
	addr, e := mail.ParseAddress(email)
	_, domain, _ := strings.Cut(email, "@")
	if len(email) > 254 || e != nil || addr.Address != email || !strings.Contains(domain, ".") || strings.ContainsAny(email, "\r\n\t") || form.Get("consent") != "yes" || !storeID.MatchString(form.Get("token")) {
		return r, 422
	}
	p, minor := parseOffer(products, form.Get("offer"), form.Get("currency"))
	if minor <= 0 {
		return r, 409
	}
	// Same form and buyer produce the same opaque reference, even on retries.
	hash := s.checkout.mac("order-v1", []byte(form.Encode()))
	id := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(hash[:16])
	in := storeRequest{ID: id, Offer: p.Offer, Email: email, Currency: form.Get("currency"), Created: now, Minor: minor}
	return review{Request: in, Product: p.Title, Through: p.Through}, 200
}

func (s *storefront) handler(pages *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		page := storePage{Section: "store", Title: "Store · Shanraq"}
		render := func(code int, msg string) {
			page.Message = msg
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			if err := pages.ExecuteTemplate(w, "layout", page); err != nil {
				slog.Error("store template failed", "error", err)
			}
		}
		sandbox := r.URL.Path == "/store/sandbox"
		var products []listing
		if sandbox {
			peer, err := netip.ParseAddrPort(r.RemoteAddr)
			host, _, _ := net.SplitHostPort(r.Host)
			if s.production || !s.checkout.sandbox || err != nil || !peer.Addr().IsLoopback() || (host != "localhost" && host != "127.0.0.1" && host != "::1") {
				http.NotFound(w, r)
				return
			}
		} else {
			var err error
			products, err = s.catalog()
			if err != nil {
				http.Error(w, "Store temporarily unavailable.", 503)
				return
			}
			for _, p := range products {
				if p.Kind == "book" {
					page.Books = append(page.Books, p)
				} else {
					page.Software = append(page.Software, p)
				}
			}
		}
		now := time.Now().UTC()
		show := func(rv review, stage string) {
			page.Title = "Checkout · Shanraq Store"
			summary := s.checkout.summary(rv, stage)
			page.Checkout = &summary
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			render(200, "")
		}
		if r.Method != http.MethodPost {
			if sandbox {
				currency, minor := "KZT", int64(100000)
				if r.URL.Query().Get("currency") == "USD" {
					currency, minor = "USD", 250
				}
				show(review{Product: "Sample Go handbook", Sandbox: true, Request: storeRequest{ID: rand.Text(), Currency: currency, Minor: minor, Email: "reader@example.com", Created: now}}, "review")
			} else {
				render(200, "")
			}
			return
		}
		if !sandbox && s.dir == "" {
			http.NotFound(w, r)
			return
		}
		origin := "http://" + r.Host
		if s.production {
			origin = "https://shanraq.com"
		}
		if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != origin {
			http.Error(w, "Invalid origin", 403)
			return
		}
		decision, err := s.limiter.Allow(r.Context(), ratelimit.Policy{Name: "order" + r.URL.Path, Every: time.Minute, Burst: 8}, siteClient(r, s.production))
		if err != nil || !decision.Allowed {
			w.Header().Set("Retry-After", "60")
			render(429, "Too many requests. Try again in a minute.")
			return
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if media != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
			render(400, "Check the order form.")
			return
		}
		form := r.PostForm
		if r.URL.Path == "/store" {
			rv, status := s.review(form, products, now)
			if status != 200 {
				render(status, "Check the current offer, email and consent before trying again.")
				return
			}
			show(rv, "review")
			return
		}
		rv, ok := s.checkout.verify(form.Get("ticket"), sandbox, now)
		if !ok || len(form["ticket"]) != 1 {
			render(409, "This checkout is invalid or expired. Start again from the store.")
			return
		}
		if sandbox {
			outcome := form.Get("outcome")
			if len(form) != 2 || len(form["outcome"]) != 1 || (outcome != "approved" && outcome != "declined" && outcome != "cancelled") {
				http.Error(w, "Unknown simulation", 400)
				return
			}
			show(rv, outcome)
			return
		}
		in := rv.Request
		p, minor := parseOffer(products, in.Offer, in.Currency)
		if len(form) != 1 || minor <= 0 || minor != in.Minor || p.Title != rv.Product || p.Through != rv.Through {
			render(409, "The offer has changed. Review the new terms before placing your order.")
			return
		}
		if err := s.enqueue(in); err != nil {
			render(503, "We could not save your order. Please try again later.")
			return
		}
		show(rv, "pending")
	}
}
