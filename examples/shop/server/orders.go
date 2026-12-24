package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"

	"shanraq.com/jethttp/web"
)

type item struct {
	ID       int `json:"id"`
	Quantity int `json:"quantity"`
}

type purchase struct {
	CartVersion     *int64 `json:"cart_version,omitempty"`
	CheckoutVersion int64  `json:"checkout_version,omitempty"`
	Payment         string `json:"payment,omitempty"`
	Request         string `json:"request_id"`
	Delivery        string `json:"delivery"`
	Address         int64  `json:"address_id"`
	Total           int    `json:"expected_total_cents"`
	Promo           string `json:"promo"`
	Redeem          int    `json:"redeem"`
	Lines           []item `json:"lines"`
}

type line struct {
	item
	Name  string `json:"name"`
	Cents int    `json:"cents"`
}

type receipt struct {
	shippingQuote
	Payment     string `json:"payment"`
	Lines       []line `json:"lines"`
	Delivery    string `json:"delivery"`
	Destination string `json:"destination,omitempty"`
	Total       int    `json:"total_cents"`
	Discount    int    `json:"discount_cents"`
	Percent     int    `json:"percent"`
	Redeemed    int    `json:"redeemed"`
}

type rewards struct {
	Personal int `json:"personal"`
	Spent    int `json:"spent"`
	Points   int `json:"points"`
}

func balance(ctx context.Context, q queryer, owner string) (rewards, error) {
	var b rewards
	err := q.QueryRowContext(ctx, `SELECT coalesce(sum(paid),0),coalesce(sum(paid/100-(receipt->>'redeemed')::int),0),
 coalesce((SELECT percent FROM shanraq.tea_customer_rates WHERE username=$1),0)
 FROM (SELECT receipt,CASE WHEN status='completed' THEN `+goodsPaidSQL+` ELSE 0 END AS paid
 FROM shanraq.tea_orders WHERE username=$1 AND status NOT IN ('cancelled','refunded')) t`, owner).Scan(&b.Spent, &b.Points, &b.Personal)
	b.Points = max(0, b.Points)
	return b, err
}

func (s store) balance(r *web.Request, owner string) (any, error) {
	return balance(r.Context(), s.db, owner)
}

const fullReceipt = `receipt || jsonb_build_object('id',id,'status',status,'created',created,
 'payment_status',CASE
 WHEN status='refunded' THEN 'refunded'
 WHEN receipt->>'payment' IS NULL THEN 'legacy'
 WHEN receipt->>'payment'='on_receipt' THEN CASE status WHEN 'completed' THEN 'paid' WHEN 'cancelled' THEN 'void' ELSE 'due' END
 WHEN status='cancelled' THEN 'refunded' ELSE 'paid' END)`

func (s store) orders(r *web.Request, owner string) (any, error) {
	return s.listOrders(r, owner, false)
}
func (s store) allOrders(r *web.Request, owner string) (any, error) {
	if customer := r.URL.Query().Get("customer"); customer != "" {
		return s.listOrders(r, customer, false)
	}
	return s.listOrders(r, owner, true)
}
func (s store) listOrders(r *web.Request, owner string, admin bool) (any, error) {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return nil, problem("invalid_request")
		}
		before = id
	}
	return queryJSON(r.Context(), s.db, `SELECT coalesce(jsonb_agg(o ORDER BY id DESC),'[]') FROM
 (SELECT id,`+fullReceipt+` || jsonb_build_object('customer',username) AS o FROM shanraq.tea_orders
 WHERE ($3 OR username=$1) AND ($2::bigint=0 OR id<$2) ORDER BY id DESC LIMIT 20) t`, owner, before, admin)
}

var requestID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func (s store) place(r *web.Request, owner string) (any, error) {
	var in purchase
	if decode(r, &in) != nil || !requestID.MatchString(in.Request) || len(in.Lines) == 0 {
		return nil, problem("invalid_request")
	}
	if !validLines(in.Lines) {
		return nil, problem("invalid_request")
	}
	ctx := r.Context()
	return s.write(ctx, owner, func(tx *sql.Tx) (any, error) {
		request, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		var same bool
		var prior []byte
		err = tx.QueryRowContext(ctx, `SELECT request=$3::jsonb,`+fullReceipt+` FROM shanraq.tea_orders WHERE username=$1 AND request_id=$2`, owner, in.Request, string(request)).Scan(&same, &prior)
		if err == nil {
			if !same {
				return nil, problem("order_changed")
			}
			return json.RawMessage(prior), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err = consumeCart(ctx, tx, owner, in); err != nil {
			return nil, err
		}
		settings, err := lockedCheckout(ctx, tx, in.CheckoutVersion)
		if err != nil {
			return nil, err
		}
		out := receipt{Delivery: in.Delivery, Payment: in.Payment}
		switch {
		case in.Delivery == "Demo delivery" && in.Address > 0:
			err = tx.QueryRowContext(ctx, "SELECT address FROM shanraq.tea_addresses WHERE username=$1 AND id=$2", owner, in.Address).Scan(&out.Destination)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem("address_changed")
			}
			if err != nil {
				return nil, err
			}
		case in.Delivery == "Store pickup" && in.Address == 0:
			out.Destination = settings.Address
		default:
			return nil, problem("invalid_address")
		}
		b, err := balance(ctx, tx, owner)
		if err != nil {
			return nil, err
		}
		var promo promotion
		if in.Promo != "" {
			promo, err = findPromotion(ctx, tx, in.Promo)
			if err != nil {
				return nil, err
			}
		}
		if b.Spent >= 25000 {
			out.Percent = 10
		} else if b.Spent >= 10000 {
			out.Percent = 5
		}
		subtotal := 0
		for _, p := range in.Lines {
			l := line{item: p}
			err = tx.QueryRowContext(ctx, `UPDATE shanraq.tea_products SET stock=stock-$2 WHERE id=$1 AND stock>=$2 AND NOT archived AND NOT EXISTS (SELECT FROM shanraq.tea_products parent WHERE parent.id=tea_products.parent_id AND parent.archived)
     RETURNING name||' · '||variant,greatest(1,(cents*(100-discount)+50)/100)`, p.ID, p.Quantity).Scan(&l.Name, &l.Cents)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, problem("stock_unavailable")
			}
			if err != nil {
				return nil, err
			}
			out.Lines = append(out.Lines, l)
			subtotal += l.Cents * l.Quantity
		}
		if subtotal < promo.Minimum {
			return nil, problem("promotion_minimum")
		}
		out.Percent = max(out.Percent, promo.Percent, b.Personal)
		out.Discount = int(int64(subtotal) * int64(out.Percent) / 100)
		if in.Redeem != 0 {
			if in.Redeem != min(b.Points, subtotal-out.Discount-1) {
				return nil, problem("invalid_points")
			}
			out.Redeemed = in.Redeem
		}
		out.shippingQuote, err = s.shipping.Quote(settings, in.Delivery, subtotal-out.Discount)
		if err != nil {
			return nil, err
		}
		out.Total = subtotal - out.Discount - out.Redeemed + out.Fee
		if out.Total != in.Total {
			return nil, problem("price_changed")
		}
		if err = s.payments.AuthorizeDemo(settings, in.Payment, out.Total); err != nil {
			return nil, err
		}
		body, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		var id int64
		err = tx.QueryRowContext(ctx, `INSERT INTO shanraq.tea_orders(username,request_id,request,receipt)
    VALUES ($1,$2,$3,$4) RETURNING id`, owner, in.Request, string(request), string(body)).Scan(&id)
		if err != nil {
			return nil, err
		}
		if err = s.recordPayment(ctx, tx, id, out, "placed", owner, ""); err != nil {
			return nil, err
		}
		return queryJSON(ctx, tx, `SELECT `+fullReceipt+` FROM shanraq.tea_orders WHERE id=$1`, id)
	})
}

func (s store) cancel(r *web.Request, owner string) (any, error) {
	return s.transition(r, owner, false)
}
func (s store) fulfill(r *web.Request, actor string) (any, error) {
	return s.transition(r, actor, true)
}
func (s store) transition(r *web.Request, owner string, admin bool) (any, error) {
	var in struct {
		ID   int64  `json:"id"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	if decode(r, &in) != nil || in.ID <= 0 {
		return nil, problem("invalid_request")
	}
	allowed := in.From == "placed" && in.To == "cancelled"
	if admin {
		allowed = allowed || (in.From == "placed" && in.To == "processing") ||
			(in.From == "processing" && (in.To == "completed" || in.To == "cancelled"))
	}
	if !allowed {
		return nil, problem("invalid_request")
	}
	actor := owner
	ctx := r.Context()
	if admin {
		err := s.db.QueryRowContext(ctx, "SELECT username FROM shanraq.tea_orders WHERE id=$1", in.ID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem("order_changed")
		}
		if err != nil {
			return nil, err
		}
	}
	return s.write(ctx, owner, func(tx *sql.Tx) (any, error) {
		var body []byte
		err := tx.QueryRowContext(ctx, `UPDATE shanraq.tea_orders SET status=$4
    WHERE username=$1 AND id=$2 AND status=$3 RETURNING receipt`, owner, in.ID, in.From, in.To).Scan(&body)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem("order_changed")
		}
		if err != nil {
			return nil, err
		}
		if in.To == "processing" {
			return true, nil
		}
		var o receipt
		if err = json.Unmarshal(body, &o); err != nil {
			return nil, err
		}
		reason := ""
		if in.To == "cancelled" {
			reason = "cancelled"
		}
		if err = s.recordPayment(ctx, tx, in.ID, o, in.To, actor, reason); err != nil {
			return nil, err
		}
		if in.To != "cancelled" {
			return true, nil
		}
		for _, p := range o.Lines {
			if _, err = tx.ExecContext(ctx, "UPDATE shanraq.tea_products SET stock=stock+$2 WHERE id=$1", p.ID, p.Quantity); err != nil {
				return nil, err
			}
		}
		return true, nil
	})
}
