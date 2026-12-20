//go:build shanraq_perf

package shanraq

import (
	"errors"
	"net"
	"net/http"

	"shanraq.com/config"
	"shanraq.com/observe"
)

// BenchmarkServer uses Run's router and transport selection. A nil monitor
// selects the ID-only profile shared by all comparison adapters.
func BenchmarkServer(cfg config.HTTP, routes http.Handler, monitor *observe.Monitor, onState func(net.Conn, http.ConnState)) (httpEngine, error) {
	plan := planRoutes(routes)
	if cfg.PublicNativeHTTP {
		if monitor == nil {
			return nil, errors.New("shanraq: public native benchmarks require a monitor")
		}
		return plan.publicEngine(cfg, runOptions{monitor: monitor}, onState)
	}
	var h http.Handler
	if monitor != nil {
		h = plan.monitored(cfg, monitor)
	} else {
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Request-Id", observe.BenchmarkRequestID())
			routes.ServeHTTP(w, r)
		})
	}
	standard := NewServer(h)
	standard.ConnState = onState
	return plan.engine(cfg, runOptions{}, standard)
}
