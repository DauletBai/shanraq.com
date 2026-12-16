package shanraq

import (
	"net/http"
	"sync/atomic"

	"shanraq.com/internal/respond"
)

// LimitConcurrency bounds simultaneous handler calls without queuing.
// Reuse the returned middleware to share a budget across routes in one
// process. Excess requests receive HTTP 503. A nonpositive limit panics
// during setup. Keep readiness and other independent routes outside it.
func LimitConcurrency(maxActive int) func(http.Handler) http.Handler {
	if maxActive <= 0 {
		panic("shanraq: concurrency limit must be positive")
	}
	var active atomic.Int64
	return func(next http.Handler) http.Handler {
		if next == nil {
			panic("shanraq: nil HTTP handler")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for {
				n := active.Load()
				if n >= int64(maxActive) {
					busyResponse(w)
					return
				}
				if active.CompareAndSwap(n, n+1) {
					break
				}
			}
			defer active.Add(-1)
			next.ServeHTTP(w, r)
		})
	}
}

func busyResponse(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "1")
	respond.Write(w, http.StatusServiceUnavailable, "application/json", []byte(`{"error":"service_unavailable"}`))
}
