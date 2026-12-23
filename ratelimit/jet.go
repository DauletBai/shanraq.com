package ratelimit

import (
	"context"
	"math"
	"time"

	shnrq "shanraq.com"
)

// BySubject shares a token bucket per authenticated subject. Run after
// JetHTTP authentication. Anonymous requests cannot consume shared quota.
// Invalid policy is a registration error.
func (l *Limiter) BySubject(p Policy) shnrq.Middleware {
	if err := p.Validate(); err != nil {
		panic(err)
	}
	return func(next shnrq.Action) shnrq.Action {
		return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
			if in.Subject == "" {
				return shnrq.Reply{Status: 403, Body: []byte(`{"error":"rate_limit_identity_required"}`)}
			}
			d, err := l.Allow(ctx, p, "user:"+in.Subject)
			if err != nil {
				return shnrq.Reply{Status: 503, Body: []byte(`{"error":"rate_limit_unavailable"}`)}
			}
			if d.Allowed {
				return next(ctx, in)
			}
			seconds := 1 + (d.RetryAfter-1)/time.Second
			return shnrq.Reply{Status: 429, RetryAfterSeconds: uint32(min(seconds, math.MaxUint32)), Body: []byte(`{"error":"rate_limited"}`)}
		}
	}
}
