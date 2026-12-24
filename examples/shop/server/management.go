package main

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"time"

	"shanraq.com/jethttp/web"
)

// Only an operator with local database access can grant or remove this role.
// Incrementing revision invalidates sessions opened before the role changed.
func setAdmin(ctx context.Context, db *sql.DB, name string, grant bool) error {
	var changed string
	return db.QueryRowContext(ctx, `UPDATE shanraq.accounts SET revision=revision+1,
 roles=(roles-'admin') || CASE WHEN $2 THEN '["admin"]'::jsonb ELSE '[]'::jsonb END
 WHERE username=$1 AND NOT disabled RETURNING username`, name, grant).Scan(&changed)
}

func (s store) inventory(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, `SELECT coalesce(jsonb_agg(t),'[]') FROM (
 SELECT id,version,name||' · '||variant as name,stock,low_stock,
 coalesce((SELECT jsonb_agg(m ORDER BY m.at DESC) FROM
 (SELECT at,prior AS "before",current_stock AS "after" FROM shanraq.tea_stock_log
 WHERE product=p.id ORDER BY id DESC LIMIT 5)m),'[]') AS changes
 FROM shanraq.tea_products p WHERE `+visible+` ORDER BY id) t`)
}

func (s store) adjust(r *web.Request, _ string) (any, error) {
	var in struct {
		ID      int64 `json:"id"`
		Version int64 `json:"version"`
		Stock   *int  `json:"stock"`
		Low     *int  `json:"low_stock"`
	}
	if decode(r, &in) != nil || in.Stock == nil || in.Low == nil || *in.Stock < 0 || *in.Stock > 1000000 || *in.Low < 0 || *in.Low > 1000000 {
		return nil, problem("invalid_inventory")
	}
	result, err := s.db.ExecContext(r.Context(), `UPDATE shanraq.tea_products SET stock=$3,low_stock=$4 WHERE id=$1 AND version=$2 AND NOT archived`, in.ID, in.Version, *in.Stock, *in.Low)
	if err != nil {
		return nil, err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil, problem("inventory_changed")
	}
	return true, nil
}

type promotion struct {
	Code    string `json:"code"`
	Percent int    `json:"percent"`
	Minimum int    `json:"minimum_cents"`
	Expires string `json:"expires"`
	Active  bool   `json:"active"`
}

var promoCode = regexp.MustCompile("^[A-Z0-9_-]{3,24}$")

func findPromotion(ctx context.Context, q queryer, code string) (promotion, error) {
	var p promotion
	err := q.QueryRowContext(ctx, `SELECT code,percent,minimum_cents FROM shanraq.tea_promos
 WHERE code=$1 AND active AND expires >= (now() AT TIME ZONE 'UTC')::date FOR SHARE`, code).Scan(&p.Code, &p.Percent, &p.Minimum)
	if errors.Is(err, sql.ErrNoRows) {
		err = problem("invalid_promotion")
	}
	return p, err
}
func (s store) promotion(r *web.Request, _ string) (any, error) {
	var in struct {
		Code string `json:"code"`
	}
	if decode(r, &in) != nil {
		return nil, problem("invalid_promotion")
	}
	p, err := findPromotion(r.Context(), s.db, in.Code)
	return map[string]any{"code": p.Code, "percent": p.Percent, "minimum_cents": p.Minimum}, err
}
func (s store) promotions(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, `SELECT coalesce(jsonb_agg(p ORDER BY code),'[]') FROM shanraq.tea_promos p`)
}
func (s store) savePromo(r *web.Request, _ string) (any, error) {
	var p promotion
	if decode(r, &p) != nil || !promoCode.MatchString(p.Code) || p.Percent < 1 || p.Percent > 90 || p.Minimum < 0 || p.Minimum > 1000000 {
		return nil, problem("invalid_promotion")
	}
	if _, err := time.Parse(time.DateOnly, p.Expires); err != nil || p.Expires < time.Now().UTC().Format(time.DateOnly) {
		return nil, problem("invalid_promotion")
	}
	res, err := s.db.ExecContext(r.Context(), `INSERT INTO shanraq.tea_promos AS p VALUES ($1,$2,$3,$4,$5)
 ON CONFLICT(code) DO UPDATE SET active=excluded.active
 WHERE (p.percent,p.minimum_cents,p.expires)=(excluded.percent,excluded.minimum_cents,excluded.expires)`, p.Code, p.Percent, p.Minimum, p.Expires, p.Active)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, problem("code_taken")
	}
	return true, nil
}

// Allocate every cent of discounts and redeemed points across the original
// lines by rounding cumulative savings, including receipts from the first schema.
const reportSQL = `WITH period AS (
 SELECT (now() AT TIME ZONE 'UTC')::date-($1::int-1) AS start
), orders AS (
 SELECT id, status, (created AT TIME ZONE 'UTC')::date AS day,
 (receipt->>'total_cents')::bigint AS paid,coalesce((receipt->>'shipping_cents')::int,0) AS shipping,receipt
 FROM shanraq.tea_orders,period WHERE created >= (start::timestamp AT TIME ZONE 'UTC')
), daily AS (
 SELECT day, count(*) orders,sum(paid) cents FROM orders WHERE status='completed' GROUP BY day
), lines AS (
 SELECT o.id,seq,paid-shipping AS paid,l->>'name' AS name,(l->>'id')::int AS sku,
 (l->>'quantity')::int AS units,(l->>'quantity')::bigint*(l->>'cents')::int AS gross
 FROM orders o CROSS JOIN LATERAL jsonb_array_elements(receipt->'lines') WITH ORDINALITY AS parts(l,seq)
 WHERE status='completed'
), sums AS (
 SELECT *,sum(gross) OVER (PARTITION BY id) AS total,
 sum(gross) OVER (PARTITION BY id ORDER BY seq) AS running FROM lines
), ranked AS (
 SELECT sku AS id,(array_agg(name ORDER BY id DESC))[1] AS name,sum(units) AS units,
 sum(gross-div(running*(total-paid),total)+div((running-gross)*(total-paid),total)) AS cents
 FROM sums GROUP BY sku ORDER BY units DESC,cents DESC,sku LIMIT 5
)
SELECT jsonb_build_object('start',start,
 'open',(SELECT count(*) FROM orders WHERE status IN ('placed','processing')),
 'refunded',(SELECT count(*) FROM orders WHERE status='refunded'),
 'cancelled',(SELECT count(*) FROM orders WHERE status='cancelled'),
 'daily',coalesce((SELECT jsonb_agg(d ORDER BY day) FROM daily d),'[]'),
 'shipping_cents',(SELECT coalesce(sum(shipping),0) FROM orders WHERE status='completed'),
 'units',coalesce((SELECT sum(units) FROM lines),0),
 'top',coalesce((SELECT jsonb_agg(t ORDER BY units DESC,cents DESC,id) FROM ranked t),'[]'))
FROM period`

func (s store) sales(r *web.Request, _ string) (any, error) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || (days != 7 && days != 30 && days != 90) {
		return nil, problem("invalid_request")
	}
	return queryJSON(r.Context(), s.db, reportSQL, days)
}
