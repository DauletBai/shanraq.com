//go:build shanraq_perf

package readhttp

import (
	"context"
	"log/slog"
	"net/http"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

// BenchmarkScopes gives the separate benchmark adapter the actual
// ReadHTTP request lifetime without running its parser or dispatcher.
// Each connection has one owner. The handler may retain its own context.
type BenchmarkScopes struct {
	batch  requestScopes
	fields webpolicy.BufferedHeaders
	logger *slog.Logger
}

func NewBenchmarkScopes(parent context.Context) *BenchmarkScopes {
	return &BenchmarkScopes{batch: newRequestScopes(parent), logger: slog.Default()}
}

func (b *BenchmarkScopes) Send(w http.ResponseWriter, route *respond.Lookup, value, id string) error {
	b.batch.input = webpolicy.TransportRequest{Headers: &b.fields, Match: respond.LookupMatch{Route: route}}
	ctx, cancel := b.batch.begin()
	defer b.batch.end(ctx, cancel)
	if slot := b.batch.input.Identity; slot != nil {
		*slot = webpolicy.Identity{ID: id, Logger: b.logger}
	} else {
		// Only eager cancellation needs a separate identity allocation.
		ctx = context.WithValue(ctx, webpolicy.IdentityKey{}, &webpolicy.Identity{ID: id, Logger: b.logger})
	}
	b.batch.input = webpolicy.TransportRequest{}
	return route.Send(w, ctx, value)
}
