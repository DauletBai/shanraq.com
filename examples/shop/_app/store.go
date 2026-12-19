package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/auth"
)

func registerStore(mux *http.ServeMux, db *sql.DB, users *auth.Sessions) {
	admin := users.RequireRole("admin")
	mux.HandleFunc("GET /products/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		var found bool
		if err = db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT FROM products WHERE id=$1 AND NOT archived)", id).Scan(&found); err != nil {
			shnrq.WriteError(w, r, err)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, files, "public/index.html")
	})
	mux.Handle("GET /api/admin/promotions", admin(listPromotions(db)))
	mux.Handle("POST /api/admin/promotions", admin(savePromotion(db)))
	mux.Handle("POST /api/promotion", checkPromotion(db))
	mux.Handle("GET /api/account/rewards", users.Require()(accountRewards(db)))
	mux.Handle("GET /api/products", catalog(db, false))
	mux.Handle("GET /api/account/orders", users.Require()(history(db, false)))
	mux.Handle("GET /api/admin/orders", admin(history(db, true)))
	mux.Handle("GET /api/admin/inventory", admin(inventory(db)))
	mux.Handle("POST /api/admin/inventory", admin(updateInventory(db)))
	mux.Handle("GET /api/admin/sales", admin(sales(db)))
	mux.Handle("GET /api/admin/products", admin(catalog(db, true)))
	mux.Handle("POST /api/admin/products", admin(saveProduct(db)))
	mux.Handle("GET /api/products/{id}/photo", productPhoto(db))
	mux.Handle("GET /api/storefront", storefrontSettings(db))
	mux.Handle("POST /api/admin/storefront", admin(storefrontSettings(db)))
	mux.Handle("POST /api/admin/orders", admin(updateOrder(db, true)))
	mux.Handle("POST /api/account/orders/cancel", users.Require()(updateOrder(db, false)))
}

func updateOrder(db *sql.DB, admin bool) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (statusChange, error) {
		change, err := shnrq.Decode[statusChange](r, 1024)
		if err != nil {
			return change, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if !admin && (change.From != "placed" || change.To != "cancelled") {
			return change, &shnrq.Problem{Status: 422, Code: "invalid_transition"}
		}
		return change, change.apply(ctx, db, admin)
	})
}

func catalog(db *sql.DB, all bool) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) ([]product, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		rows, err := db.QueryContext(ctx, `SELECT id,name,origin,cents,stock,description,version,archived,category,coalesce(parent_id,0),variant,discount,sale_cents,photo IS NOT NULL
            FROM products WHERE $1 OR NOT archived ORDER BY id`, all)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []product{}
		for rows.Next() {
			var p product
			if err := rows.Scan(&p.ID, &p.Name, &p.Origin, &p.Cents, &p.Stock, &p.Description, &p.Version, &p.Archived, &p.Category, &p.Parent, &p.Variant, &p.Discount, &p.Sale, &p.HasPhoto); err != nil {
				return nil, err
			}
			list = append(list, p)
		}
		return list, rows.Err()
	})
}

type purchase struct {
	Promo    string          `json:"promo"`
	Percent  int64           `json:"percent"`
	Discount int64           `json:"discount_cents"`
	Redeemed int64           `json:"redeemed"`
	ID       int64           `json:"id"`
	Customer string          `json:"customer"`
	Delivery string          `json:"delivery"`
	Status   string          `json:"status"`
	Created  time.Time       `json:"created"`
	Total    int64           `json:"total_cents"`
	Items    string          `json:"items"`
	Lines    json.RawMessage `json:"lines"`
}

func history(db *sql.DB, all bool) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) ([]purchase, error) {
		buyer, _ := auth.Current(r.Context())
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		var before int64
		if value := r.URL.Query().Get("before"); value != "" {
			var err error
			before, err = strconv.ParseInt(value, 10, 64)
			if err != nil || before <= 0 {
				return nil, &shnrq.Problem{Status: 400, Code: "invalid_cursor"}
			}
		}
		rows, err := db.QueryContext(ctx, `SELECT o.id,coalesce(o.customer,''),o.delivery,o.status,o.created_at,o.total_cents,o.promo,o.percent,o.discount_cents,o.redeemed,
            receipt.items,receipt.lines
            FROM (SELECT * FROM orders WHERE ($1 OR customer=$2) AND ($3::bigint=0 OR id<$3)
                  ORDER BY id DESC LIMIT 20) o
            CROSS JOIN LATERAL (
                SELECT string_agg(quantity || ' × ' || product_name, ', ' ORDER BY product_id) AS items,
                       json_agg(json_build_object('id',product_id,'name',product_name,
                                'quantity',quantity,'cents',cents) ORDER BY product_id) AS lines
                FROM order_lines WHERE order_id=o.id
            ) receipt ORDER BY o.id DESC`, all, buyer.Username, before)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []purchase{}
		for rows.Next() {
			var p purchase
			if err := rows.Scan(&p.ID, &p.Customer, &p.Delivery, &p.Status, &p.Created, &p.Total, &p.Promo, &p.Percent, &p.Discount, &p.Redeemed, &p.Items, &p.Lines); err != nil {
				return nil, err
			}
			list = append(list, p)
		}
		return list, rows.Err()
	})
}

type statusChange struct {
	ID   int64  `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

func (c statusChange) apply(ctx context.Context, db *sql.DB, admin bool) error {
	if !(c.From == "placed" && (c.To == "processing" || c.To == "cancelled") ||
		c.From == "processing" && (c.To == "completed" || c.To == "cancelled")) {
		return &shnrq.Problem{Status: 422, Code: "invalid_transition"}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	// Claim the transition and verify ownership in the same row update.
	buyer, _ := auth.Current(ctx)
	err = tx.QueryRowContext(ctx, `UPDATE orders SET status=$1
		WHERE id=$2 AND status=$3 AND ($4 OR customer=$5) RETURNING id`, c.To, c.ID, c.From, admin, buyer.Username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return &shnrq.Problem{Status: 409, Code: "order_changed"}
	}
	if err != nil {
		return err
	}
	if c.To == "cancelled" {
		// Lock products in checkout order. Only the winning transition restores stock.
		if _, err = tx.ExecContext(ctx, `WITH locked AS MATERIALIZED (
            SELECT p.id,l.quantity FROM products p JOIN order_lines l ON l.product_id=p.id
            WHERE l.order_id=$1 ORDER BY p.id FOR UPDATE OF p
        ) UPDATE products p SET stock=p.stock+l.quantity,version=p.version+1
          FROM locked l WHERE p.id=l.id`, id); err != nil {
			return err
		}
	}
	if c.To == "completed" || c.To == "cancelled" {
		if err := settleRewards(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
