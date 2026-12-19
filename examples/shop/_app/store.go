package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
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
	mux.Handle("GET /api/products", catalog(db, false))
	mux.Handle("GET /api/account/orders", users.Require()(history(db, false)))
	mux.Handle("GET /api/admin/orders", admin(history(db, true)))
	mux.Handle("GET /api/admin/products", admin(catalog(db, true)))
	mux.Handle("POST /api/admin/products", admin(shnrq.JSON(200, func(r *http.Request) (product, error) {
		p, err := shnrq.Decode[product](r, 8192)
		if err != nil {
			return p, err
		}
		p.Name = strings.TrimSpace(p.Name)
		p.Origin = strings.TrimSpace(p.Origin)
		p.Description = strings.TrimSpace(p.Description)
		if p.Name == "" || len(p.Name) > 60 || p.Origin == "" || len(p.Origin) > 100 || len(p.Description) > 1500 || strings.ContainsRune(p.Name+p.Origin+p.Description, 0) || p.Cents < 1 || p.Cents > 1000000 || p.Stock < 0 || p.Stock > 1000000 || p.ID < 0 || p.ID > 2147483647 || (p.ID == 0) != (p.Version == 0) {
			return p, &shnrq.Problem{Status: 422, Code: "invalid_product"}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if p.ID == 0 {
			err = db.QueryRowContext(ctx, `INSERT INTO products(name,origin,description,cents,stock,archived)
                VALUES ($1,$2,$3,$4,$5,$6) RETURNING id,version`, p.Name, p.Origin, p.Description, p.Cents, p.Stock, p.Archived).Scan(&p.ID, &p.Version)
		} else {
			err = db.QueryRowContext(ctx, `UPDATE products SET name=$1,origin=$2,description=$3,cents=$4,
                stock=$5,archived=$6,version=version+1 WHERE id=$7 AND version=$8 RETURNING version`,
				p.Name, p.Origin, p.Description, p.Cents, p.Stock, p.Archived, p.ID, p.Version).Scan(&p.Version)
			if errors.Is(err, sql.ErrNoRows) {
				return p, &shnrq.Problem{Status: 409, Code: "product_changed"}
			}
		}
		return p, err
	})))
	mux.Handle("POST /api/admin/orders", admin(shnrq.JSON(200, func(r *http.Request) (statusChange, error) {
		change, err := shnrq.Decode[statusChange](r, 1024)
		if err != nil {
			return change, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		return change, change.apply(ctx, db)
	})))
}

func catalog(db *sql.DB, all bool) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) ([]product, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		rows, err := db.QueryContext(ctx, `SELECT id,name,origin,cents,stock,description,version,archived
            FROM products WHERE $1 OR NOT archived ORDER BY id`, all)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []product{}
		for rows.Next() {
			var p product
			if err := rows.Scan(&p.ID, &p.Name, &p.Origin, &p.Cents, &p.Stock, &p.Description, &p.Version, &p.Archived); err != nil {
				return nil, err
			}
			list = append(list, p)
		}
		return list, rows.Err()
	})
}

type purchase struct {
	ID       int64     `json:"id"`
	Customer string    `json:"customer"`
	Delivery string    `json:"delivery"`
	Status   string    `json:"status"`
	Created  time.Time `json:"created"`
	Total    int64     `json:"total_cents"`
	Items    string    `json:"items"`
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
		rows, err := db.QueryContext(ctx, `SELECT o.id,coalesce(o.customer,''),o.delivery,o.status,o.created_at,o.total_cents,
            (SELECT string_agg(l.quantity || ' × ' || l.product_name, ', ' ORDER BY l.product_id)
             FROM order_lines l WHERE l.order_id=o.id)
            FROM orders o WHERE ($1 OR o.customer=$2) AND ($3::bigint=0 OR o.id<$3)
            ORDER BY o.id DESC LIMIT 20`, all, buyer.Username, before)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []purchase{}
		for rows.Next() {
			var p purchase
			if err := rows.Scan(&p.ID, &p.Customer, &p.Delivery, &p.Status, &p.Created, &p.Total, &p.Items); err != nil {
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

func (c statusChange) apply(ctx context.Context, db *sql.DB) error {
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
	err = tx.QueryRowContext(ctx, "UPDATE orders SET status=$1 WHERE id=$2 AND status=$3 RETURNING id", c.To, c.ID, c.From).Scan(&id)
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
	return tx.Commit()
}
