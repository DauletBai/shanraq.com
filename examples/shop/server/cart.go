package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"shanraq.com/jethttp/web"
)

type basket struct {
	Version int64  `json:"version"`
	Lines   []item `json:"lines"`
}

// Canonical order also gives concurrent checkouts a consistent inventory lock order.
func validLines(lines []item) bool {
	if lines == nil || len(lines) > 20 {
		return false
	}
	slices.SortFunc(lines, func(a, b item) int { return cmp.Compare(a.ID, b.ID) })
	for i, p := range lines {
		if p.ID <= 0 || p.ID > 2147483647 || p.Quantity < 1 || p.Quantity > 20 || i > 0 && p.ID == lines[i-1].ID {
			return false
		}
	}
	return true
}

func (s store) cart(r *web.Request, owner string) (any, error) {
	return queryJSON(r.Context(), s.db, `SELECT coalesce(
        (SELECT jsonb_build_object('version',version,'lines',lines) FROM shanraq.tea_carts WHERE username=$1),
        '{"version":0,"lines":[]}'::jsonb)`, owner)
}

func (s store) saveCart(r *web.Request, owner string) (any, error) {
	var in basket
	if decode(r, &in) != nil || in.Version < 0 || !validLines(in.Lines) {
		return nil, problem("invalid_cart")
	}
	ctx := r.Context()
	return s.write(ctx, owner, func(tx *sql.Tx) (any, error) {
		lines, err := json.Marshal(in.Lines)
		if err != nil {
			return nil, err
		}
		// Account writes are serialized by store.write. Never reserve stock here.
		var version int64
		err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT version FROM shanraq.tea_carts WHERE username=$1),0)`, owner).Scan(&version)
		if err != nil {
			return nil, err
		}
		if version != in.Version {
			return nil, problem("cart_changed")
		}
		var available int
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM jsonb_to_recordset($1::jsonb) AS wanted(id integer,quantity integer)
           JOIN shanraq.tea_products p ON p.id=wanted.id
           LEFT JOIN shanraq.tea_products parent ON parent.id=p.parent_id
           WHERE NOT p.archived AND NOT coalesce(parent.archived,false) AND p.stock>=wanted.quantity`, string(lines)).Scan(&available)
		if err != nil {
			return nil, err
		}
		if available != len(in.Lines) {
			return nil, problem("stock_unavailable")
		}
		in.Version++
		_, err = tx.ExecContext(ctx, `INSERT INTO shanraq.tea_carts(username,version,lines) VALUES ($1,$2,$3::jsonb)
           ON CONFLICT(username) DO UPDATE SET version=excluded.version,lines=excluded.lines`, owner, in.Version, string(lines))
		return in, err
	})
}

// Called after idempotency lookup. A rejected order rolls this change back.
func consumeCart(ctx context.Context, tx *sql.Tx, owner string, in purchase) error {
	// Legacy direct orders never consume a saved cart.
	if in.CartVersion == nil {
		return nil
	}
	lines, err := json.Marshal(in.Lines)
	if err != nil {
		return err
	}
	var version int64
	err = tx.QueryRowContext(ctx, `UPDATE shanraq.tea_carts SET version=version+1, lines='[]'
       WHERE username=$1 AND version=$2 AND lines=$3::jsonb RETURNING version`, owner, *in.CartVersion, string(lines)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return problem("cart_changed")
	}
	return err
}
