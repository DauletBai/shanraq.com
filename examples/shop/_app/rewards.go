package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/auth"
)

type promotion struct {
	Code    string `json:"code"`
	Percent int64  `json:"percent"`
	Minimum int64  `json:"minimum_cents"`
	Expires string `json:"expires"`
	Active  bool   `json:"active"`
}

var codePattern = regexp.MustCompile(`^[A-Z0-9_-]{3,24}$`)

func normalize(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

func listPromotions(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) ([]promotion, error) {
		rows, err := db.QueryContext(r.Context(), `SELECT code,percent,minimum_cents,to_char(expires,'YYYY-MM-DD'),active
            FROM promotions ORDER BY expires DESC,code`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []promotion{}
		for rows.Next() {
			var p promotion
			if err := rows.Scan(&p.Code, &p.Percent, &p.Minimum, &p.Expires, &p.Active); err != nil {
				return nil, err
			}
			list = append(list, p)
		}
		return list, rows.Err()
	})
}

func savePromotion(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (promotion, error) {
		p, err := shnrq.Decode[promotion](r, 1024)
		if err != nil {
			return p, err
		}
		p.Code = normalize(p.Code)
		_, err = time.Parse(time.DateOnly, p.Expires)
		if err != nil || !codePattern.MatchString(p.Code) || p.Percent < 1 || p.Percent > 90 ||
			p.Minimum < 0 || p.Minimum > 1000000 || p.Expires < time.Now().UTC().Format(time.DateOnly) {
			return p, &shnrq.Problem{Status: 422, Code: "invalid_promotion"}
		}
		// Never reuse a code for different terms. Only its availability can change.
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err = db.QueryRowContext(ctx, `INSERT INTO promotions(code,percent,minimum_cents,expires,active)
            VALUES ($1,$2,$3,$4::text::date,$5) ON CONFLICT(code) DO UPDATE SET active=excluded.active
            WHERE promotions.percent=excluded.percent AND promotions.minimum_cents=excluded.minimum_cents
            AND promotions.expires=excluded.expires RETURNING active`, p.Code, p.Percent, p.Minimum, p.Expires, p.Active).Scan(&p.Active)
		if errors.Is(err, sql.ErrNoRows) {
			return p, &shnrq.Problem{Status: 409, Code: "code_taken"}
		}
		return p, err
	})
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func lookupPromotion(ctx context.Context, q queryer, code string) (promotion, error) {
	p := promotion{Code: code, Active: true}
	err := q.QueryRowContext(ctx, `SELECT percent,minimum_cents,to_char(expires,'YYYY-MM-DD')
        FROM promotions WHERE code=$1 AND active AND expires >= (statement_timestamp() AT TIME ZONE 'UTC')::date
        FOR SHARE`, code).Scan(&p.Percent, &p.Minimum, &p.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return p, &shnrq.Problem{Status: 422, Code: "invalid_promotion"}
	}
	return p, err
}

func checkPromotion(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (promotion, error) {
		input, err := shnrq.Decode[struct {
			Code string `json:"code"`
		}](r, 512)
		if err != nil {
			return promotion{}, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		return lookupPromotion(ctx, db, normalize(input.Code))
	})
}

type rewards struct {
	Points int64 `json:"points"`
	Spent  int64 `json:"spent"`
}

func accountRewards(db *sql.DB) http.Handler {
	return shnrq.JSON(200, func(r *http.Request) (rewards, error) {
		buyer, _ := auth.Current(r.Context())
		var b rewards
		err := db.QueryRowContext(r.Context(), "SELECT points,spent FROM rewards WHERE customer=$1", buyer.Username).Scan(&b.Points, &b.Spent)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return b, err
	})
}

// Lock the member balance until the order and its lines commit together.
func applyRewards(ctx context.Context, tx *sql.Tx, customer string, o order, subtotal int64) (percent, discount int64, err error) {
	var b rewards
	if customer != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO rewards(customer) VALUES($1) ON CONFLICT DO NOTHING", customer); err != nil {
			return
		}
		err = tx.QueryRowContext(ctx, "SELECT points,spent FROM rewards WHERE customer=$1 FOR UPDATE", customer).Scan(&b.Points, &b.Spent)
		if err != nil {
			return
		}
		switch {
		case b.Spent >= 25000:
			percent = 10
		case b.Spent >= 10000:
			percent = 5
		}
	}
	if o.Promo != "" {
		p, e := lookupPromotion(ctx, tx, o.Promo)
		if e != nil {
			return 0, 0, e
		}
		if subtotal < p.Minimum {
			return 0, 0, &shnrq.Problem{Status: 422, Code: "promotion_minimum"}
		}
		percent = max(percent, p.Percent)
	}
	discount = subtotal * percent / 100
	if o.Redeem < 0 || o.Redeem > b.Points || o.Redeem >= subtotal-discount {
		return 0, 0, &shnrq.Problem{Status: 422, Code: "invalid_points"}
	}
	if o.Redeem > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE rewards SET points=points-$2 WHERE customer=$1", customer, o.Redeem)
	}
	return
}

// The guarded status transition in change.apply prevents duplicate credits.
func settleRewards(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO rewards(customer,spent,points)
        SELECT customer, CASE WHEN status='completed' THEN total_cents ELSE 0 END,
            CASE WHEN status='completed' THEN total_cents/100 ELSE redeemed END
        FROM orders WHERE id=$1 AND customer IS NOT NULL
        ON CONFLICT(customer) DO UPDATE SET spent=rewards.spent+excluded.spent,
            points=rewards.points+excluded.points`, id)
	return err
}
