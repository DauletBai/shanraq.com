package main

import (
	"database/sql"
	"errors"
	"strings"

	"shanraq.com/jethttp/web"
)

// Use the same merchandise amount as the loyalty balance, including points spent.
const goodsPaidSQL = "(receipt->>'total_cents')::int-coalesce((receipt->>'shipping_cents')::int,0)"

// Keep the lifetime totals independent of the filters. The directory never returns
// account credentials, permissions or delivery addresses.
const customersSQL = `WITH purchases AS (
 SELECT username, count(*) AS completed, sum(` + goodsPaidSQL + `) AS spent, max(created) AS last_purchase
 FROM shanraq.tea_orders WHERE status='completed' GROUP BY username
), customers AS (
 SELECT a.username, coalesce(p.completed,0) AS completed, coalesce(p.spent,0) AS spent,
 p.last_purchase, coalesce(r.percent,0) AS personal, coalesce(r.version,0) AS version
 FROM shanraq.accounts a
 LEFT JOIN purchases p USING(username)
 LEFT JOIN shanraq.tea_customer_rates r USING(username)
 WHERE NOT a.disabled
), page AS (
 SELECT * FROM customers
 WHERE strpos(lower(username),lower($1))>0 AND ($3='' OR username>$3)
 AND CASE $2::text WHEN 'new' THEN completed=0 WHEN 'once' THEN completed=1
 WHEN 'repeat' THEN completed>=2 WHEN 'personal' THEN personal>0 ELSE true END
 ORDER BY username LIMIT 21
)
SELECT jsonb_build_object('total',count(*),'buyers',count(*) FILTER (WHERE completed>0),
 'repeat',count(*) FILTER (WHERE completed>=2),
 'more',(SELECT count(*)>20 FROM page),
 'rows',coalesce((SELECT jsonb_agg(p ORDER BY username) FROM (SELECT * FROM page ORDER BY username LIMIT 20) p),'[]'))
 FROM customers`

func (s store) customers(r *web.Request, _ string) (any, error) {
	q := r.URL.Query()
	search, segment, after := strings.TrimSpace(q.Get("q")), q.Get("segment"), q.Get("after")
	if len(search) > 128 || len(after) > 128 || strings.ContainsRune(search+after, 0) {
		return nil, problem("invalid_request")
	}
	switch segment {
	case "", "new", "once", "repeat", "personal":
		return queryJSON(r.Context(), s.db, customersSQL, search, segment, after)
	default:
		return nil, problem("invalid_request")
	}
}

func (s store) saveCustomer(r *web.Request, _ string) (any, error) {
	var in struct {
		Username string `json:"username"`
		Personal *int   `json:"personal"`
		Version  *int64 `json:"version"`
	}
	if decode(r, &in) != nil || in.Username == "" || len(in.Username) > 128 || strings.ContainsRune(in.Username, 0) ||
		in.Personal == nil || *in.Personal < 0 || *in.Personal > 50 || in.Version == nil || *in.Version < 0 {
		return nil, problem("invalid_customer")
	}
	ctx := r.Context()
	// Serialize with checkout on the shopper's account. Keep a version even after reset.
	result, err := s.write(ctx, in.Username, func(tx *sql.Tx) (any, error) {
		const returning = " RETURNING jsonb_build_object('personal',percent,'version',version)"
		stmt := `UPDATE shanraq.tea_customer_rates SET percent=$2,version=version+1 WHERE username=$1 AND version=$3`
		args := []any{in.Username, *in.Personal}
		if *in.Version == 0 {
			stmt = `INSERT INTO shanraq.tea_customer_rates(username,percent) VALUES ($1,$2) ON CONFLICT DO NOTHING`
		} else {
			args = append(args, *in.Version)
		}
		next, err := queryJSON(ctx, tx, stmt+returning, args...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem("customer_changed")
		}
		return next, err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("invalid_customer")
	}
	return result, err
}
