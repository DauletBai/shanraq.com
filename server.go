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
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if stopErr := server.Shutdown(shutdown); stopErr != nil {
			_ = server.Close()
			return stopErr
		}
		err = <-done
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
