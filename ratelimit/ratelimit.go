// Package ratelimit controls request rates with a continuously refilling
// token bucket. One timestamp per identity represents all outstanding work.
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"
)

// Policy sets the initial burst and the interval to restore one request.
// A name identifies routes that share a quota. Changing the rate or burst
// starts a separate quota.
type Policy struct {
	Name  string
	Every time.Duration
	Burst int
}

// Validate checks the refill interval, name and burst before registration.
func (p Policy) Validate() error {
	switch {
	case strings.TrimSpace(p.Name) == "":
		return errors.New("ratelimit: policy name required")
	case p.Every < time.Microsecond || p.Every%time.Microsecond != 0:
		return errors.New("ratelimit: interval must be a positive whole number of microseconds")
	case p.Burst < 1 || int64(p.Burst) > math.MaxInt64/int64(p.Every):
		return errors.New("ratelimit: positive burst with a representable refill time required")
	}
	return nil
}

// Decision describes the quota immediately after an attempt.
// RetryAfter is zero on success. Rejected attempts never extend the wait.
type Decision struct {
	Allowed    bool
	Remaining  int
	RetryAfter time.Duration
}

// ErrCapacity means every slot in the memory store has an active quota.
var ErrCapacity = errors.New("ratelimit: memory capacity reached")

type store interface {
	take(context.Context, [32]byte, Policy) (bool, time.Duration, error)
	prune(context.Context) (int64, error)
}

// Limiter is safe to share across handlers and policies.
type Limiter struct{ store store }

// Allow attempts to consume one unit for a trusted identity.
func (l *Limiter) Allow(ctx context.Context, p Policy, key string) (Decision, error) {
	if err := p.Validate(); err != nil {
		return Decision{}, err
	}
	if key == "" {
		return Decision{}, errors.New("ratelimit: identity required")
	}
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	allowed, debt, err := l.store.take(ctx, digest(p, key), p)
	if err != nil {
		return Decision{}, err
	}
	if !allowed {
		return Decision{RetryAfter: debt - time.Duration(p.Burst-1)*p.Every}, nil
	}
	return Decision{Allowed: true, Remaining: int((p.Every*time.Duration(p.Burst) - debt) / p.Every)}, nil
}

// Store only a fixed-size key. Length-prefix the name so compound keys
// remain distinct even when application identifiers contain separators.
func digest(p Policy, key string) [32]byte {
	var prefix [24]byte
	binary.BigEndian.PutUint64(prefix[:8], uint64(p.Every))
	binary.BigEndian.PutUint64(prefix[8:16], uint64(p.Burst))
	binary.BigEndian.PutUint64(prefix[16:], uint64(len(p.Name)))
	h := sha256.New()
	h.Write(prefix[:])
	h.Write([]byte(p.Name))
	h.Write([]byte(key))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// Prune removes fully replenished quotas. It never resets active limits.
func (l *Limiter) Prune(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return l.store.prune(ctx)
}
