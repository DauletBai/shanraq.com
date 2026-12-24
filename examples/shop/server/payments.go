package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"shanraq.com/jethttp/web"
)

// Event is a local decision only. Never contact an external gateway inside an order transaction.
func (simulatedPayments) Event(method, status string) (string, error) {
	if method == "" && (status == "cancelled" || status == "completed") {
		return "", nil
	} // pre-payment receipt
	if method != "card" && method != "on_receipt" {
		return "", problem("invalid_payment")
	}
	switch status {
	case "placed":
		if method == "card" {
			return "captured", nil
		}
		return "due", nil
	case "completed":
		if method == "card" {
			return "", nil
		}
		return "captured", nil
	case "cancelled":
		if method == "card" {
			return "refunded", nil
		}
		return "void", nil
	case "refunded":
		return "refunded", nil
	}
	return "", problem("payment_changed")
}

func (s store) recordPayment(ctx context.Context, tx *sql.Tx, id int64, o receipt, status, actor, reason string) error {
	kind, err := s.payments.Event(o.Payment, status)
	if err != nil || kind == "" {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shanraq.tea_payment_events(order_id,kind,amount_cents,actor,reason)
 VALUES ($1,$2,$3,$4,$5)`, id, kind, o.Total, actor, reason)
	return err
}

// Refunds are full, including shipping. The order ID identifies a single reversal.
// A fulfilled order does not imply a physical return to inventory.
func (s store) refund(r *web.Request, actor string) (any, error) {
	var in struct {
		ID     int64  `json:"id"`
		Total  int    `json:"expected_total_cents"`
		Reason string `json:"reason"`
	}
	if decode(r, &in) != nil || in.ID <= 0 || in.Total <= 0 {
		return nil, problem("invalid_refund")
	}
	switch in.Reason {
	case "returned", "duplicate", "service":
	default:
		return nil, problem("invalid_refund")
	}
	ctx := r.Context()
	var owner string
	err := s.db.QueryRowContext(ctx, "SELECT username FROM shanraq.tea_orders WHERE id=$1", in.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("payment_changed")
	}
	if err != nil {
		return nil, err
	}
	return s.write(ctx, owner, func(tx *sql.Tx) (any, error) {
		var status, prior string
		var raw []byte
		err := tx.QueryRowContext(ctx, `SELECT o.status,o.receipt,coalesce(r.reason,'')
   FROM shanraq.tea_orders o JOIN shanraq.tea_payment_events c ON c.order_id=o.id AND c.kind='captured'
   LEFT JOIN shanraq.tea_payment_events r ON r.order_id=o.id AND r.kind='refunded'
   WHERE o.id=$1 AND o.username=$2 AND c.amount_cents=$3 FOR UPDATE OF o`, in.ID, owner, in.Total).Scan(&status, &raw, &prior)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem("payment_changed")
		}
		if err != nil {
			return nil, err
		}
		var o receipt
		if err = json.Unmarshal(raw, &o); err != nil {
			return nil, err
		}
		if o.Total != in.Total {
			return nil, problem("payment_changed")
		}
		if status == "refunded" && prior == in.Reason {
			return true, nil
		}
		if status != "completed" || prior != "" {
			return nil, problem("payment_changed")
		}
		if err = s.recordPayment(ctx, tx, in.ID, o, "refunded", actor, in.Reason); err != nil {
			return nil, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE shanraq.tea_orders SET status='refunded' WHERE id=$1", in.ID)
		return true, err
	})
}

func (s store) paymentReport(r *web.Request, _ string) (any, error) {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return nil, problem("invalid_request")
		}
		before = id
	}
	// Read totals and the requested page from one snapshot. Never send delivery details.
	return queryJSON(r.Context(), s.db, `WITH totals AS (
 SELECT coalesce(sum(amount_cents) FILTER (WHERE kind='captured'),0) captured,
 coalesce(sum(amount_cents) FILTER (WHERE kind='refunded'),0) refunded,
 coalesce(sum(amount_cents) FILTER (WHERE kind='due' AND status IN ('placed','processing')),0) due
 FROM shanraq.tea_payment_events e JOIN shanraq.tea_orders o ON o.id=e.order_id
 ), page AS (
 SELECT id,status,receipt->>'payment' payment,(receipt->>'total_cents')::bigint total_cents,
 (SELECT jsonb_agg(jsonb_build_object('kind',kind,'amount_cents',amount_cents,'created',created,'actor',actor,'reason',reason)
   ORDER BY CASE kind WHEN 'due' THEN 1 WHEN 'captured' THEN 2 ELSE 3 END)
  FROM shanraq.tea_payment_events WHERE order_id=o.id) events
 FROM shanraq.tea_orders o WHERE ($1::bigint=0 OR id<$1)
 AND EXISTS (SELECT 1 FROM shanraq.tea_payment_events WHERE order_id=o.id)
 ORDER BY id DESC LIMIT 20
 )
 SELECT jsonb_build_object('captured_cents',captured,'refunded_cents',refunded,'net_cents',captured-refunded,
 'due_cents',due,'more',EXISTS (SELECT 1 FROM shanraq.tea_payment_events WHERE order_id<(SELECT min(id) FROM page)),
 'orders',coalesce((SELECT jsonb_agg(page ORDER BY id DESC) FROM page),'[]')) FROM totals`, before)
}
