package readhttp

import (
	"errors"
	"net/http"
	"net/netip"

	"shanraq.com/config"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
	"shanraq.com/security"
)

// NewPublic enables marked reads on a non-loopback TCP listener.
// Supply a fresh plain HTTP server with a direct mux, positive timeouts
// and header limit. NewPublic takes ownership of standard and installs
// a shared host policy and monitor. Applications normally use shanraq.Run.
func NewPublic(standard *http.Server, cfg config.HTTP, monitor *observe.Monitor) (*Server, error) {
	if !cfg.PublicNativeHTTP {
		return nil, errors.New("readhttp: public native HTTP is disabled")
	}
	if err := cfg.ValidatePublicNativeHTTP(); err != nil {
		return nil, err
	}
	if standard == nil || standard.TLSConfig != nil || standard.ReadHeaderTimeout <= 0 ||
		standard.ReadTimeout <= 0 || standard.WriteTimeout <= 0 || standard.IdleTimeout <= 0 || standard.MaxHeaderBytes <= 0 {
		return nil, errors.New("readhttp: public mode requires a plain HTTP server with timeouts and a header limit")
	}
	var routes *http.ServeMux
	switch h := standard.Handler.(type) {
	case respond.LookupMux:
		routes = h.ServeMux
	case *http.ServeMux:
		routes = h
	}
	if routes == nil {
		return nil, errors.New("readhttp: expected a direct mux")
	}
	if monitor == nil {
		monitor = observe.New(observe.Options{AccessLog: cfg.AccessLog})
	}
	standard.Handler = monitor.HTTP(security.Policy{AllowedHosts: cfg.AllowedHosts}.Wrap(standard.Handler))
	s := NewMixed(standard, routes)
	s.native.publicAddr = netip.MustParseAddrPort(cfg.Addr) // validated above
	return s, nil
}
