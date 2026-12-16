package shanraq

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"

	"shanraq.com/config"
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
	if cfg.Production && len(cfg.AllowedHosts) == 0 {
		panic("shanraq: production requires allowed hosts")
	}
	policy := security.Policy{AllowedHosts: cfg.AllowedHosts}
	if monitor == nil {
		monitor = observe.New(observe.Options{AccessLog: cfg.AccessLog})
	}
	return monitor.HTTP(policy.Wrap(routes))
}

// Run serves an application using settings from config.LoadHTTP. Pass the
// same lifetime context to observe.ReadyUntil. Cancellation starts the drain
// delay before the server stops accepting connections and waits for handlers.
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
	addr, err := netip.ParseAddrPort(cfg.Addr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return errors.New("shanraq: readhttp requires a loopback IP and port")
	}
	return run(ctx, cfg, routes, runOptions{readOnly: true})
}

type runOptions struct {
	monitor  *observe.Monitor
	tls      *tls.Config
	readOnly bool
}

func (o runOptions) engine(h http.Handler) httpEngine {
	if o.readOnly {
		return &readhttp.Server{Handler: h}
	}
	s := NewServer(h)
	if o.tls != nil {
		s.TLSConfig = o.tls
		return tlsEngine{Server: s}
	}
	return s
}

func run(ctx context.Context, cfg config.HTTP, routes http.Handler, opts runOptions) error {
	if cfg.Addr == "" || cfg.ShutdownTimeout <= 0 || cfg.DrainDelay < 0 || cfg.Production && len(cfg.AllowedHosts) == 0 {
		return errors.New("shanraq: invalid HTTP configuration")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	server := opts.engine(monitoredHandler(cfg, routes, opts.monitor))
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr().String(), "production", cfg.Production, "read_only", opts.readOnly, "tls", opts.tls != nil)
	return serve(ctx, ln, server, cfg.DrainDelay, cfg.ShutdownTimeout)
}
