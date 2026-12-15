package shanraq

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// NewServer returns an HTTP server with bounded headers and I/O deadlines.
// Adjust the returned server before serving long uploads or streaming responses.
func NewServer(h http.Handler) *http.Server {
	if h == nil {
		panic("shanraq: nil HTTP handler")
	}
	return &http.Server{
		Handler: h, MaxHeaderBytes: 64 << 10,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 90 * time.Second,
	}
}

// ListenAndServe runs h until cancellation, allowing ten seconds to drain requests.
func ListenAndServe(ctx context.Context, addr string, h http.Handler) error {
	server := NewServer(h)
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return Serve(ctx, ln, server, 10*time.Second)
}

// Serve takes ownership of ln. An expired shutdown deadline forces connections closed.
func Serve(ctx context.Context, ln net.Listener, server *http.Server, grace time.Duration) error {
	return serve(ctx, ln, server, 0, grace)
}

// ServeTLS serves HTTPS with the same listener ownership and graceful shutdown
// as Serve. The standard server negotiates HTTP/2 and HTTP/1.1. Configure
// server.Protocols and server.HTTP2 before starting to override its defaults.
// Pass empty paths when server.TLSConfig already supplies the certificate.
func ServeTLS(ctx context.Context, ln net.Listener, server *http.Server, certFile, keyFile string, grace time.Duration) error {
	return serve(ctx, ln, tlsEngine{server, certFile, keyFile}, 0, grace)
}

type tlsEngine struct {
	*http.Server
	certFile, keyFile string
}

func (s tlsEngine) Serve(ln net.Listener) error {
	// Certificate setup can fail before net/http takes over the listener.
	defer ln.Close()
	return s.ServeTLS(ln, s.certFile, s.keyFile)
}

type httpEngine interface {
	Serve(net.Listener) error
	Shutdown(context.Context) error
	Close() error
}

func serve(ctx context.Context, ln net.Listener, server httpEngine, delay, grace time.Duration) error {
	done := make(chan error, 1)
	go func() {
		err := server.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if delay > 0 {
			select {
			case err := <-done:
				return err
			case <-time.After(delay):
			}
		}
		shutdown, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if stopErr := server.Shutdown(shutdown); stopErr != nil {
			_ = server.Close()
			return stopErr
		}
		return <-done
	}
}
