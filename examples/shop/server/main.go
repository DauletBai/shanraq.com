// Tea House is a local HTTPS example. Use a dedicated, disposable database.
package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"embed"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io/fs"
	"log"
	"os"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"shanraq.com/assets"
	"shanraq.com/auth"
	"shanraq.com/examples/shop"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

//go:embed migrations
var migrations embed.FS

func migrate(ctx context.Context, db *sql.DB) error {
	script, err := postgres.Script(migrations, "migrations")
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(729408561956); CREATE SCHEMA IF NOT EXISTS shanraq`); err != nil {
		return err
	}
	var installed, shopInstalled bool
	if err = tx.QueryRowContext(ctx, `SELECT to_regclass('shanraq.accounts') IS NOT NULL, to_regclass('shanraq.tea_orders') IS NOT NULL`).Scan(&installed, &shopInstalled); err != nil {
		return err
	}
	if installed != shopInstalled {
		return errors.New("use an empty database dedicated to Tea House")
	}
	if !installed {
		if _, err = tx.ExecContext(ctx, postgres.SessionsSQL+"\n"+postgres.SecuritySQL); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, script); err != nil {
		return err
	}
	return tx.Commit()
}

func main() {
	if os.Getenv("SHOP_DATABASE_URL") == "" {
		log.Fatal("Set SHOP_DATABASE_URL to a dedicated Tea House database")
	}
	db, err := sql.Open("pgx", os.Getenv("SHOP_DATABASE_URL"))
	if err != nil {
		log.Fatal("Invalid shop database configuration")
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err = migrate(ctx, db); err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 3 || (os.Args[1] != "grant-admin" && os.Args[1] != "revoke-admin") {
			log.Fatal("usage: grant-admin|revoke-admin username")
		}
		if err = setAdmin(ctx, db, strings.ToLower(os.Args[2]), os.Args[1] == "grant-admin"); err != nil {
			log.Fatal(err)
		}
		log.Print("Role updated. Sign in again.")
		return
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("SHOP_CERT"), os.Getenv("SHOP_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	h, err := routes(db)
	if err != nil {
		log.Fatal(err)
	}
	const addr = "127.0.0.1:18443"
	srv, err := web.New([]string{addr, "localhost:18443"}, 2<<20, h)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := tls.Listen("tcp4", addr, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		log.Fatal(err)
	}
	log.Print("Tea House at https://" + addr)
	log.Fatal(srv.Serve(ln))
}

type store struct {
	db       *sql.DB
	shipping shippingProvider
	payments paymentProvider
}

type endpoint func(*web.Request, string) (any, error)
type problem string

func (p problem) Error() string { return string(p) }

func serve(fn endpoint) web.Handler {
	return func(w *web.Response, r *web.Request) {
		w.Header().Set("Cache-Control", "no-store")
		owner, _ := auth.Subject(r.Context())
		// A stale tab must not modify a different account after a session switch.
		if owner != "" && r.Header.Get("X-Shop-Account") != owner {
			web.JSON(w, 403, map[string]string{"error": "forbidden"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		result, err := fn(r.WithContext(ctx), owner)
		if err == nil {
			web.JSON(w, 200, result)
			return
		}
		var code problem
		status := 422
		if !errors.As(err, &code) {
			status = 500
			code = "internal_error"
		}
		switch code {
		case "payment_changed", "cart_changed", "customer_changed", "checkout_changed", "document_changed", "order_changed", "stock_unavailable", "price_changed", "settings_changed", "product_changed", "inventory_changed", "duplicate_variant", "code_taken":
			status = 409
		}
		web.JSON(w, status, map[string]string{"error": string(code)})
	}
}

func decode(r *web.Request, v any) error {
	return decodeLimit(r, v, 16384)
}
func decodeLimit(r *web.Request, v any, limit int) error {
	if !strings.EqualFold(r.Header.Get("Content-Type"), "application/json") || len(r.Body) > limit || jsonv2.Unmarshal(r.Body, v, jsonv2.RejectUnknownMembers(true)) != nil {
		return problem("invalid_request")
	}
	return nil
}

func routes(db *sql.DB) (web.Handler, error) {
	s := store{db: db, shipping: flatRate{}, payments: simulatedPayments{}}
	a, err := auth.NewSessions(auth.NewPostgresStore(db), auth.SessionOptions{AllowRegistration: true, Roles: map[string][]string{"admin": {"manage"}}})
	if err != nil {
		return nil, err
	}
	mux := new(web.Routes)
	a.Register(mux)
	for path, fn := range map[string]endpoint{
		"GET /api/account/cart":           s.cart,
		"POST /api/account/cart":          s.saveCart,
		"GET /api/account/profile":        s.profile,
		"POST /api/account/profile":       s.change,
		"GET /api/account/orders":         s.orders,
		"POST /api/account/orders":        s.place,
		"POST /api/account/orders/cancel": s.cancel,
		"GET /api/account/rewards":        s.balance,
	} {
		mux.Handle(path, a.Require()(serve(fn)))
	}
	mux.Handle("GET /api/products", serve(s.catalog))
	mux.Handle("GET /api/checkout", serve(s.checkout))
	mux.Handle("GET /api/storefront", serve(s.storefront))
	mux.Handle("POST /api/promotion", serve(s.promotion))
	mux.Handle("GET /api/photo", s.photo)
	for path, fn := range map[string]endpoint{
		"GET /api/admin/documents":  s.documents,
		"POST /api/admin/documents": s.editDocument,
		"GET /api/admin/orders":     s.allOrders, "POST /api/admin/orders": s.fulfill,
		"GET /api/admin/payments":  s.paymentReport,
		"POST /api/admin/refunds":  s.refund,
		"GET /api/admin/sales":     s.sales,
		"GET /api/admin/inventory": s.inventory, "POST /api/admin/inventory": s.adjust,
		"GET /api/admin/products": s.products, "POST /api/admin/products": s.saveProduct,
		"GET /api/admin/promotions": s.promotions, "POST /api/admin/promotions": s.savePromo,
		"GET /api/admin/customers":   s.customers,
		"POST /api/admin/customers":  s.saveCustomer,
		"POST /api/admin/catalog":    s.saveListing,
		"POST /api/admin/checkout":   s.saveCheckout,
		"POST /api/admin/storefront": s.saveStore,
	} {
		mux.Handle(path, a.RequireRole("admin")(serve(fn)))
	}
	page, err := shop.Files.ReadFile("public/index.html")
	if err != nil {
		return nil, err
	}
	html := web.DirectHTML(page)
	productPage := s.productPage(string(page))
	for _, path := range []string{"/", "/products/{id}"} {
		mux.Handle("GET "+path, func(w *web.Response, r *web.Request) {
			w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; img-src 'self' data:")
			if path != "/" {
				productPage(w, r)
				return
			}
			html(w, r)
		})
	}
	if err = mux.Assets("/assets/", assets.Public); err != nil {
		return nil, err
	}
	files, err := fs.Sub(shop.Files, "public")
	if err != nil {
		return nil, err
	}
	for file, kind := range map[string]string{
		"owner.txt":     "text/plain; charset=utf-8",
		"privacy.txt":   "text/plain; charset=utf-8",
		"terms.txt":     "text/plain; charset=utf-8",
		"shop.css":      "text/css",
		"shop.js":       "text/javascript",
		"experience.js": "text/javascript",
		"operations.js": "text/javascript",
		"account.js":    "text/javascript",
		"cart.js":       "text/javascript",
		"dashboard.js":  "text/javascript",
		"assam.webp":    "image/webp",
		"jasmine.webp":  "image/webp",
		"rooibos.webp":  "image/webp",
	} {
		data, err := fs.ReadFile(files, file)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(file, ".txt") {
			mux.Handle("GET /api/admin/"+file, a.RequireRole("admin")(func(w *web.Response, _ *web.Request) {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Type", kind)
				w.Write(data)
			}))
			continue
		}
		mux.Handle("GET /"+file, web.Asset(kind, data))
	}
	return mux.Compile(), nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func queryJSON(ctx context.Context, q queryer, stmt string, args ...any) (json.RawMessage, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, stmt, args...).Scan(&raw)
	return raw, err
}

// Lock one shopper for the duration of a mutation, including retries and reward calculations.
func (s store) write(ctx context.Context, owner string, run func(*sql.Tx) (any, error)) (any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var name string
	if err = tx.QueryRowContext(ctx, "SELECT username FROM shanraq.accounts WHERE username=$1 AND NOT disabled FOR UPDATE", owner).Scan(&name); err != nil {
		return nil, err
	}
	result, err := run(tx)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
