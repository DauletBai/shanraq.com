package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"shanraq.com/jethttp/web"
)

type checkoutSettings struct {
	Version   int64  `json:"version"`
	Pickup    bool   `json:"pickup"`
	Address   string `json:"address"`
	Delivery  bool   `json:"delivery"`
	Fee       *int   `json:"fee_cents"`
	FreeFrom  *int   `json:"free_from_cents"`
	Days      int    `json:"days"`
	Card      bool   `json:"card"`
	OnReceipt bool   `json:"on_receipt"`
}

func (c checkoutSettings) valid() bool {
	return (c.Pickup || c.Delivery) && (c.Card || c.OnReceipt) &&
		(!c.Pickup || c.Address != "") && (c.Address == "" || validText(c.Address, 160)) && !strings.Contains(c.Address, "\n") &&
		c.Fee != nil && *c.Fee >= 0 && *c.Fee <= 1000000 &&
		c.FreeFrom != nil && *c.FreeFrom >= 0 && *c.FreeFrom <= 1000000 &&
		c.Days >= 1 && c.Days <= 90
}

const checkoutJSON = `settings || jsonb_build_object('version',version)`

func (s store) checkout(r *web.Request, _ string) (any, error) {
	return queryJSON(r.Context(), s.db, "SELECT "+checkoutJSON+" FROM shanraq.tea_checkout")
}

func (s store) saveCheckout(r *web.Request, _ string) (any, error) {
	var c checkoutSettings
	if decode(r, &c) != nil {
		return nil, problem("invalid_checkout")
	}
	c.Address = strings.TrimSpace(c.Address)
	if !c.valid() {
		return nil, problem("invalid_checkout")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	next, err := queryJSON(r.Context(), s.db, `UPDATE shanraq.tea_checkout SET settings=$1::jsonb-'version',version=version+1
 WHERE version=$2 RETURNING `+checkoutJSON, string(raw), c.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, problem("checkout_changed")
	}
	return next, err
}

func lockedCheckout(ctx context.Context, tx *sql.Tx, version int64) (checkoutSettings, error) {
	var c checkoutSettings
	raw, err := queryJSON(ctx, tx, "SELECT "+checkoutJSON+" FROM shanraq.tea_checkout WHERE version=$1 FOR SHARE", version)
	if errors.Is(err, sql.ErrNoRows) {
		return c, problem("checkout_changed")
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(raw, &c); err != nil || !c.valid() {
		return c, errors.New("invalid checkout configuration")
	}
	return c, nil
}

// Local, side-effect-free policies only. Never call a bank or carrier inside
// the inventory transaction. Remote authorization needs a separate workflow.
type shippingQuote struct {
	Fee  int `json:"shipping_cents"`
	Days int `json:"delivery_days,omitempty"`
}
type shippingProvider interface {
	Quote(checkoutSettings, string, int) (shippingQuote, error)
}
type paymentProvider interface {
	AuthorizeDemo(checkoutSettings, string, int) error
	Event(method, status string) (string, error)
}
type flatRate struct{}

func (flatRate) Quote(c checkoutSettings, method string, merchandise int) (shippingQuote, error) {
	switch {
	case method == "Store pickup" && c.Pickup:
		return shippingQuote{}, nil
	case method == "Demo delivery" && c.Delivery:
		fee := *c.Fee
		if *c.FreeFrom > 0 && merchandise >= *c.FreeFrom {
			fee = 0
		}
		return shippingQuote{Fee: fee, Days: c.Days}, nil
	default:
		return shippingQuote{}, problem("invalid_delivery")
	}
}

type simulatedPayments struct{}

func (simulatedPayments) AuthorizeDemo(c checkoutSettings, method string, total int) error {
	if total <= 0 {
		return problem("invalid_payment")
	}
	switch {
	case method == "card" && c.Card, method == "on_receipt" && c.OnReceipt:
		return nil
	case method == "decline" && c.Card:
		return problem("payment_declined")
	default:
		return problem("invalid_payment")
	}
}
