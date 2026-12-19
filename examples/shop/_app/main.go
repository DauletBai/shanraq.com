// Command shop is a local tea store with simulated payments.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	shnrq "shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/auth"
	"shanraq.com/postgres"
	"shanraq.com/security"
)

//go:embed public/* migrations/*.sql
var files embed.FS

type product struct {
	Category    string `json:"category"`
	Parent      int    `json:"parent_id"`
	Variant     string `json:"variant"`
	Discount    int    `json:"discount"`
	Sale        int    `json:"sale_cents"`
	HasPhoto    bool   `json:"has_photo"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
	Version     int64  `json:"version"`
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Origin      string `json:"origin"`
	Cents       int    `json:"cents"`
	Stock       int    `json:"stock"`
}
type line struct {
	ID       int `json:"id"`
	Quantity int `json:"quantity"`
}
type order struct {
	Promo     string `json:"promo"`
	Redeem    int64  `json:"redeem"`
	Delivery  string `json:"delivery"`
	Expected  *int64 `json:"expected_total_cents"`
	RequestID string `json:"request_id"`
	Lines     []line `json:"lines"`
}
type receipt struct {
	ID    int64 `json:"id"`
	Total int64 `json:"total_cents"`
}

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

func checkout(ctx context.Context, db *sql.DB, o order) (receipt, error) {
	var result receipt
	buyer, _ := auth.Current(ctx)
	if o.Delivery == "" {
		o.Delivery = "Store pickup"
	}
	if o.Delivery != "Store pickup" && o.Delivery != "Demo delivery" {
		return result, &shnrq.Problem{Status: 422, Code: "invalid_delivery"}
	}
	if !uuid.MatchString(o.RequestID) || len(o.Lines) == 0 || len(o.Lines) > 20 {
		return result, &shnrq.Problem{Status: 422, Code: "invalid_order"}
	}
	o.Promo = normalize(o.Promo)
	if o.Promo != "" && !codePattern.MatchString(o.Promo) {
		return result, &shnrq.Problem{Status: 422, Code: "invalid_promotion"}
	}
	// Always lock products in the same order, even for overlapping carts.
	slices.SortFunc(o.Lines, func(a, b line) int { return cmp.Compare(a.ID, b.ID) })
	for i, l := range o.Lines {
		if l.ID < 1 || l.ID > 2147483647 || l.Quantity < 1 || l.Quantity > 20 || i > 0 && o.Lines[i-1].ID == l.ID {
			return result, &shnrq.Problem{Status: 422, Code: "invalid_cart_line"}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "INSERT INTO orders(request_id,customer,delivery) VALUES ($1,NULLIF($2,''),$3) ON CONFLICT DO NOTHING RETURNING id", o.RequestID, buyer.Username, o.Delivery).Scan(&result.ID)
	if errors.Is(err, sql.ErrNoRows) {
		// A concurrent insert waits for the original checkout. Replays must match it.
		rows, err := tx.QueryContext(ctx, `SELECT o.id,o.total_cents,l.product_id,l.quantity
            FROM orders o JOIN order_lines l ON o.id=l.order_id
            WHERE o.request_id=$1 AND COALESCE(o.customer,'')=$2 AND o.delivery=$3 AND o.promo=$4 AND o.redeemed=$5 ORDER BY l.product_id`, o.RequestID, buyer.Username, o.Delivery, o.Promo, o.Redeem)
		if err != nil {
			return result, err
		}
		defer rows.Close()
		var prior []line
		for rows.Next() {
			var l line
			if err := rows.Scan(&result.ID, &result.Total, &l.ID, &l.Quantity); err != nil {
				return result, err
			}
			prior = append(prior, l)
		}
		if err := rows.Err(); err != nil {
			return result, err
		}
		if !slices.Equal(prior, o.Lines) {
			return result, &shnrq.Problem{Status: 409, Code: "order_changed"}
		}
		return result, nil
	}
	if err != nil {
		return result, err
	}
	type pricedLine struct {
		line
		name  string
		price int64
	}
	items := make([]pricedLine, 0, len(o.Lines))
	for _, l := range o.Lines {
		var price int64
		var name string
		err := tx.QueryRowContext(ctx, "UPDATE products SET stock=stock-$2,version=version+1 WHERE id=$1 AND stock >= $2 AND NOT archived RETURNING sale_cents,name || ' · ' || variant", l.ID, l.Quantity).Scan(&price, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return result, &shnrq.Problem{Status: 409, Code: "stock_unavailable"}
		}
		if err != nil {
			return result, err
		}
		items = append(items, pricedLine{l, name, price})
		result.Total += int64(l.Quantity) * price
	}
	subtotal := result.Total
	percent, discount, err := applyRewards(ctx, tx, buyer.Username, o, subtotal)
	if err != nil {
		return result, err
	}
	result.Total -= discount + o.Redeem
	if o.Expected != nil && result.Total != *o.Expected {
		return result, &shnrq.Problem{Status: 409, Code: "price_changed"}
	}
	// Allocate savings by cumulative line value so the last cent always reconciles.
	var gross, allocated int64
	for _, l := range items {
		gross += int64(l.Quantity) * l.price
		next := gross * (subtotal - result.Total) / subtotal
		if _, err = tx.ExecContext(ctx, `INSERT INTO order_lines(order_id,product_id,quantity,cents,product_name,savings)
            VALUES ($1,$2,$3,$4,$5,$6)`, result.ID, l.ID, l.Quantity, l.price, l.name, next-allocated); err != nil {
			return result, err
		}
		allocated = next
	}
	if _, err := tx.ExecContext(ctx, "UPDATE orders SET total_cents=$1,promo=$3,percent=$4,discount_cents=$5,redeemed=$6 WHERE id=$2", result.Total, result.ID, o.Promo, percent, discount, o.Redeem); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func sessions(db *sql.DB) *auth.Sessions {
	store := auth.NewPostgresStore(db)
	if db == nil {
		store = auth.NewMemoryStore()
	}
	s, err := auth.NewSessions(store, auth.SessionOptions{AllowRegistration: true, Roles: map[string][]string{"admin": {}}})
	if err != nil {
		panic(err)
	}
	return s
}

func routes(db *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	public, _ := fs.Sub(files, "public")
	mux.Handle("GET /", http.FileServerFS(public))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if _, err := db.ExecContext(ctx, "SELECT id FROM products LIMIT 0"); err != nil {
			http.Error(w, "shop unavailable", 503)
			return
		}
		w.WriteHeader(204)
	})
	users := sessions(db)
	users.Register(mux)
	registerStore(mux, db, users)
	place := shnrq.JSON(200, func(r *http.Request) (receipt, error) {
		if expected := r.Header.Get("X-Shop-Account"); expected != "" {
			buyer, _ := auth.Current(r.Context())
			if expected != buyer.Username {
				return receipt{}, &shnrq.Problem{Status: 403, Code: "account_changed"}
			}
		}
		o, err := shnrq.Decode[order](r, 4096)
		if err != nil {
			return receipt{}, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		return checkout(ctx, db, o)
	})
	mux.Handle("POST /api/orders", place)
	mux.Handle("POST /api/account/orders", users.Require()(place))
	return security.Protect(mux)
}

func run() error {
	dsn := os.Getenv("SHOP_DATABASE_URL")
	if dsn == "" {
		return errors.New("set SHOP_DATABASE_URL to a dedicated shop database or run bash demo.sh")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return errors.New("invalid SHOP_DATABASE_URL")
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	script, err := postgres.Script(files, "migrations")
	if err != nil {
		return err
	}
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err = db.ExecContext(check, script); err != nil {
		return fmt.Errorf("apply shop migrations: %w", err)
	}
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "-init" {
			return nil
		}
		if len(os.Args) != 3 || os.Args[1] != "-create-admin" {
			return errors.New("usage: shop [-init | -create-admin USERNAME]")
		}
		// Create a new account only. Never elevate a pre-existing registration.
		users := sessions(db)
		name, password := os.Args[2], rand.Text()
		if err = users.CreateUser(check, name, password); err != nil {
			return err
		}
		if err = users.SetAccess(check, name, auth.Access{Roles: []string{"admin"}}); err != nil {
			return err
		}
		fmt.Printf("New demo administrator %s · password %s\n", name, password)
		return nil
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8091"
	}
	fmt.Println("Demo shop at http://" + addr)
	return shnrq.ListenAndServe(ctx, addr, routes(db))
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
