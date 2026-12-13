package ratelimit

import (
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/observe"
)

// KeyFunc returns a trusted quota key and whether it is available.
type KeyFunc func(*http.Request) (string, bool)

// ByIP uses the direct peer address and ignores forwarding headers.
func ByIP(r *http.Request) (string, bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr()
	if err != nil {
		ip, err = netip.ParseAddr(r.RemoteAddr)
		if err != nil {
			return "", false
		}
	}
	return "ip:" + ip.Unmap().WithZone("").String(), true
}

// ByUser shares one quota across a subject's sessions and bearer tokens.
func ByUser(r *http.Request) (string, bool) {
	id, ok := auth.Subject(r.Context())
	if !ok || id == "" {
		return "", false
	}
	return "user:" + id, true
}

// ByAPIKey separates verified bearer tokens, including tokens for the same user.
func ByAPIKey(r *http.Request) (string, bool) {
	id, ok := auth.BearerID(r.Context())
	if !ok {
		return "", false
	}
	return "token:" + string(id[:]), true
}

// HTTP enforces a policy before running the wrapped handler. Place identity
// middleware before user or API key limits. Invalid configuration panics at setup.
func (l *Limiter) HTTP(p Policy, key KeyFunc) func(http.Handler) http.Handler {
	if err := p.validate(); err != nil {
		panic(err)
	}
	if key == nil {
		panic("ratelimit: key function required")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := key(r)
			if !ok || id == "" {
				w.Header().Set("Cache-Control", "no-store")
				shanraq.WriteError(w, r, &shanraq.Problem{Status: http.StatusForbidden, Code: "rate_limit_identity_required"})
				return
			}
			d, err := l.Allow(r.Context(), p, id)
			if err == nil && d.Allowed {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				if err != ErrCapacity && r.Context().Err() == nil {
					observe.Logger(r.Context()).ErrorContext(r.Context(), "rate limit unavailable", "policy", p.Name, "error", err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"rate_limit_unavailable"}`))
				return
			}
			seconds := 1 + (d.RetryAfter-1)/time.Second
			w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
			shanraq.WriteError(w, r, &shanraq.Problem{Status: http.StatusTooManyRequests, Code: "rate_limited"})
		})
	}
}
