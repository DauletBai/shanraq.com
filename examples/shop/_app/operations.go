package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	shnrq "shanraq.com"
)

type inventoryItem struct {
	ID      int             `json:"id"`
	Name    string          `json:"name"`
	Stock   int             `json:"stock"`
	Low     int             `json:"low_stock"`
	Version int64           `json:"version"`
	Changes json.RawMessage `json:"changes"`
}

func inventory(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) ([]inventoryItem, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		rows, err := db.QueryContext(ctx, `SELECT p.id,p.name || ' · ' || p.variant,p.stock,p.low_stock,p.version,
            ARRAY_TO_JSON(ARRAY(
                SELECT json_build_object('before',previous,'after',current_stock,'at',changed_at)
                FROM stock_changes WHERE product_id=p.id ORDER BY id DESC LIMIT 5
            ))
            FROM products p WHERE NOT archived ORDER BY p.id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []inventoryItem{}
		for rows.Next() {
			var item inventoryItem
			if err := rows.Scan(&item.ID, &item.Name, &item.Stock, &item.Low, &item.Version, &item.Changes); err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		return list, rows.Err()
	})
}

type inventoryUpdate struct {
	ID      int   `json:"id"`
	Version int64 `json:"version"`
	Stock   *int  `json:"stock"`
	Low     *int  `json:"low_stock"`
}

func updateInventory(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (inventoryUpdate, error) {
		change, err := shnrq.Decode[inventoryUpdate](r, 1024)
		if err != nil {
			return change, err
		}
		if change.ID < 1 || change.ID > 2147483647 || change.Version < 1 ||
			change.Stock == nil || *change.Stock < 0 || *change.Stock > 1000000 ||
			change.Low == nil || *change.Low < 0 || *change.Low > 1000000 {
			return change, &shnrq.Problem{Status: 422, Code: "invalid_inventory"}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err = db.QueryRowContext(ctx, `UPDATE products SET stock=$1,low_stock=$2,version=version+1
            WHERE id=$3 AND version=$4 AND NOT archived RETURNING version`,
			*change.Stock, *change.Low, change.ID, change.Version).Scan(&change.Version)
		if errors.Is(err, sql.ErrNoRows) {
			return change, &shnrq.Problem{Status: 409, Code: "inventory_changed"}
		}
		return change, err
	})
}

// Read order totals and line totals separately in one snapshot. Never multiply
// an order's value by its number of lines or use the current catalog price.
func sales(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (json.RawMessage, error) {
		var days int
		switch r.URL.Query().Get("days") {
		case "", "7":
			days = 7
		case "30":
			days = 30
		case "90":
			days = 90
		default:
			return nil, &shnrq.Problem{Status: 400, Code: "invalid_period"}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		end := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
		start := end.AddDate(0, 0, -days)
		var data json.RawMessage
		err := db.QueryRowContext(ctx, `WITH period AS (
            SELECT id,status,total_cents,(created_at AT TIME ZONE 'UTC')::date AS day
            FROM orders WHERE created_at >= $1 AND created_at < $2
        ), daily AS (
            SELECT day,count(*) AS orders,sum(total_cents) AS cents
            FROM period WHERE status='completed' GROUP BY day
        ), sold AS (
            SELECT l.product_id AS id, sum(l.quantity) AS units,
                   sum(l.quantity::bigint*l.cents-l.savings) AS cents, max(l.order_id) AS latest
            FROM period o JOIN order_lines l ON o.id=l.order_id
            WHERE o.status='completed' GROUP BY l.product_id
        ), leaders AS (
            SELECT s.id,l.product_name AS name,s.units,s.cents
            FROM sold s JOIN order_lines l ON l.order_id=s.latest AND l.product_id=s.id
            ORDER BY s.units DESC,s.cents DESC,s.id LIMIT 5
        )
        SELECT json_build_object(
            'start',($1::timestamptz AT TIME ZONE 'UTC')::date,
            'open',count(*) FILTER(WHERE status IN ('placed','processing')),
            'cancelled',count(*) FILTER(WHERE status='cancelled'),
            'units',(SELECT coalesce(sum(units),0) FROM sold),
            'daily',ARRAY(SELECT row_to_json(d) FROM daily d ORDER BY d.day),
            'top',ARRAY(SELECT row_to_json(t) FROM leaders t ORDER BY t.units DESC,t.cents DESC,t.id)
        ) FROM period`, start, end).Scan(&data)
		return data, err
	})
}
