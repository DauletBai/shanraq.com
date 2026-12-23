package cache

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"time"

	shnrq "shanraq.com"
)

// HTTPOptions configures a public GET endpoint. MaxBytes defaults to the engine body limit on JetHTTP.
type HTTPOptions struct {
	TTL      time.Duration
	Tags     []string
	MaxBytes int
}

// Validate checks cache lifetimes, invalidation tags and the body limit.
func (o HTTPOptions) Validate() error {
	if o.MaxBytes < 0 {
		return errors.New("cache: negative response limit")
	}
	return validate(o.TTL, o.Tags)
}

var errNotPublic = errors.New("cache: private or failed load")

// PublicJSON opts one anonymous GET action into shared JSON caching.
// Use a distinct scope per application, host and representation version.
// Do not wrap a handler that personalizes results or embeds request IDs.
func PublicJSON(c *Cache, scope string, opts HTTPOptions) shnrq.Middleware {
	if c == nil || !valid(scope) {
		panic("cache: missing public cache or scope")
	}
	if err := opts.Validate(); err != nil {
		panic(err)
	}
	if opts.MaxBytes == 0 || opts.MaxBytes > 64<<10 {
		opts.MaxBytes = 64 << 10
	}
	opts.Tags = slices.Clone(opts.Tags)
	return func(next shnrq.Action) shnrq.Action {
		return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
			if in.Method != "GET" || in.Subject != "" || in.NoCache || len(in.Body) != 0 {
				return next(ctx, in)
			}
			h := sha256.New()
			fmt.Fprintf(h, "%q %q %q %q %q %q", scope, in.Path, in.Query.Encode(), in.Accept, in.AcceptLanguage, in.UserAgent)
			key := fmt.Sprintf("jet:%x", h.Sum(nil))
			var first shnrq.Reply
			loaded := false
			data, err := c.remember(ctx, key, opts.TTL, opts.Tags, func() ([]byte, error) {
				loaded = true
				first = next(ctx, in)
				if !first.IsJSON() || first.Status != 200 || len(first.Body) > opts.MaxBytes || !jsontext.Value(first.Body).IsValid() {
					return nil, errNotPublic
				}
				return slices.Clone(first.Body), nil
			})
			if loaded {
				return first
			}
			if ctx.Err() != nil {
				return shnrq.JSON(503, "unavailable")
			}
			if err != nil || len(data) > opts.MaxBytes || !jsontext.Value(data).IsValid() {
				return next(ctx, in)
			}
			return shnrq.Reply{Status: 200, Body: slices.Clone(data)}
		}
	}
}
