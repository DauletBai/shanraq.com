package shanraq

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/security"
)

// Handler wraps an application in the same security policy and HTTP monitor
// used by Run. Use it directly for tests or with a custom server.
// Invalid policy settings, including a missing production host list, panic at startup.
func Handler(cfg config.HTTP, routes http.Handler) http.Handler {
	if cfg.Production && len(cfg.AllowedHosts) == 0 {
		panic("shanraq: production requires allowed hosts")
	}
	policy := security.Policy{AllowedHosts: cfg.AllowedHosts}
	monitor := observe.New(observe.Options{AccessLog: cfg.AccessLog})
	return monitor.HTTP(policy.Wrap(routes))
}

// Run serves an application using settings from config.LoadHTTP. Pass the
// same lifetime context to observe.ReadyUntil. Cancellation starts the drain
// delay before the server stops accepting connections and waits for handlers.
func Run(ctx context.Context, cfg config.HTTP, routes http.Handler) error {
	if cfg.Addr == "" || cfg.ShutdownTimeout <= 0 || cfg.DrainDelay < 0 || cfg.Production && len(cfg.AllowedHosts) == 0 {
		return errors.New("shanraq: invalid HTTP configuration")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	server := NewServer(Handler(cfg, routes))
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr().String(), "production", cfg.Production)
	return serve(ctx, ln, server, cfg.DrainDelay, cfg.ShutdownTimeout)
}
