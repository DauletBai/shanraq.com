package shanraq

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"shanraq.com/config"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
	"shanraq.com/security"
)

// Handler wraps an application in the same security policy and HTTP monitor
// used by Run. Use it directly for tests or with a custom server.
// Invalid policy settings, including a missing production host list, panic at startup.
func Handler(cfg config.HTTP, routes http.Handler) http.Handler {
	return monitoredHandler(cfg, routes, nil)
}

func monitoredHandler(cfg config.HTTP, routes http.Handler, monitor *observe.Monitor) http.Handler {
	return planRoutes(routes).monitored(cfg, monitor)
}

// Inspect only the exact router passed by the caller. Middleware must
// remain in the dispatch path even when it embeds a Shanraq Mux.
type routePlan struct {
	handler http.Handler
	typed   *http.ServeMux
	bounded bool
}

func planRoutes(routes http.Handler) routePlan {
	if mux, ok := routes.(*Mux); ok && mux != nil && mux.lookups.Len() != 0 {
		return routePlan{
			handler: respond.LookupMux{ServeMux: &mux.ServeMux, Index: &mux.lookups},
			typed:   &mux.ServeMux,
			bounded: mux.bounded,
		}
	}
	return routePlan{handler: routes}
}

func (p routePlan) monitored(cfg config.HTTP, monitor *observe.Monitor) http.Handler {
	if cfg.Production && len(cfg.AllowedHosts) == 0 {
		panic("shanraq: production requires allowed hosts")
	}
	policy := security.Policy{AllowedHosts: cfg.AllowedHosts}
	if monitor == nil {
		monitor = observe.New(observe.Options{AccessLog: cfg.AccessLog})
	}
	return monitor.HTTP(policy.Wrap(p.handler))
}

// Run serves an application using settings from config.LoadHTTP. Pass the
// same lifetime context to observe.ReadyUntil. Cancellation starts the drain
// delay before the server stops accepting connections and waits for handlers.
//
// By default, a directly mounted *[Mux] with [GetBoundedJSON] routes,
// a numeric loopback address and an explicit host allowlist enable
// [readhttp.NewMixed]. Eligible HTTP/1.1 reads can use [readhttp.Server]
// at any load. Other requests transfer the connection to the standard
// server before dispatch. It stays there until close. Set cfg.StandardHTTP
// to use Go's standard server for the entire application.
// Set cfg.PublicNativeHTTP to opt into marked reads on a non-loopback
// address with an explicit host allowlist. This requires a direct *Mux.
func Run(ctx context.Context, cfg config.HTTP, routes http.Handler) error {
	return RunWithMonitor(ctx, cfg, routes, nil)
}

// RunWithMonitor serves routes using a caller-owned HTTP monitor. Its logging
// options take precedence over cfg.AccessLog. A nil monitor uses Run's defaults.
func RunWithMonitor(ctx context.Context, cfg config.HTTP, routes http.Handler, monitor *observe.Monitor) error {
	return run(ctx, cfg, routes, runOptions{monitor: monitor})
}

// RunTLS terminates HTTPS directly using the same middleware, drain delay
// and shutdown timeout as Run. Supply a server certificate or a certificate
// callback. For custom HTTP/2 limits or a pre-bound listener use ServeTLS.
func RunTLS(ctx context.Context, cfg config.HTTP, routes http.Handler, tc *tls.Config) error {
	if tc == nil || len(tc.Certificates) == 0 && tc.GetCertificate == nil && tc.GetConfigForClient == nil {
		return errors.New("shanraq: RunTLS requires a server certificate or certificate callback")
	}
	return run(ctx, cfg, routes, runOptions{tls: tc.Clone()})
}

// RunReadOnly serves bounded GET and HEAD routes behind a trusted local
// HTTP/1.1 proxy. It requires a numeric loopback address and uses the same
// host policy, monitor and shutdown settings as Run. Use Run for public
// listeners, request bodies, streaming or upgrades.
func RunReadOnly(ctx context.Context, cfg config.HTTP, routes http.Handler) error {
	if cfg.ValidateNativeHTTP() != nil {
		return errors.New("shanraq: readhttp requires a loopback IP and port")
	}
	return run(ctx, cfg, routes, runOptions{readOnly: true})
}

type runOptions struct {
	monitor  *observe.Monitor
	tls      *tls.Config
	readOnly bool
}

func (o runOptions) server(cfg config.HTTP, routes http.Handler) (httpEngine, error) {
	plan := planRoutes(routes)
	if cfg.PublicNativeHTTP {
		return plan.publicEngine(cfg, o, nil)
	}
	return plan.engine(cfg, o, NewServer(plan.monitored(cfg, o.monitor)))
}

func (p routePlan) publicEngine(cfg config.HTTP, o runOptions, onState func(net.Conn, http.ConnState)) (httpEngine, error) {
	if o.tls != nil || o.readOnly || !p.bounded {
		return nil, errors.New("shanraq: HTTP_PUBLIC_NATIVE requires Run with a direct Mux and GetBoundedJSON routes")
	}
	standard := NewServer(p.handler)
	standard.ConnState = onState
	return readhttp.NewPublic(standard, cfg, o.monitor)
}

func (p routePlan) engine(cfg config.HTTP, o runOptions, s *http.Server) (httpEngine, error) {
	if o.readOnly {
		return &readhttp.Server{Handler: s.Handler}, nil
	}
	if o.tls != nil {
		s.TLSConfig = o.tls
		return tlsEngine{Server: s}, nil
	}
	if cfg.NativeHTTP && cfg.StandardHTTP {
		return nil, errors.New("shanraq: conflicting HTTP transport settings")
	}
	if cfg.NativeHTTP {
		if err := cfg.ValidateNativeHTTP(); err != nil {
			return nil, err
		}
		if p.typed != nil {
			return readhttp.NewNative(s, p.typed), nil
		}
	} else if p.bounded && !cfg.StandardHTTP && len(cfg.AllowedHosts) > 0 && cfg.ValidateNativeHTTP() == nil {
		return readhttp.NewMixed(s, p.typed), nil
	}
	return s, nil
}

func run(ctx context.Context, cfg config.HTTP, routes http.Handler, opts runOptions) error {
	if cfg.Addr == "" || cfg.ShutdownTimeout <= 0 || cfg.DrainDelay < 0 || cfg.Production && len(cfg.AllowedHosts) == 0 {
		return errors.New("shanraq: invalid HTTP configuration")
	}
	server, err := opts.server(cfg, routes)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return err
	}
	_, bounded := server.(*readhttp.Server)
	slog.Info("listening", "addr", ln.Addr().String(), "production", cfg.Production, "read_only", opts.readOnly, "native", bounded && !opts.readOnly, "tls", opts.tls != nil)
	return serve(ctx, ln, server, cfg.DrainDelay, cfg.ShutdownTimeout)
}
