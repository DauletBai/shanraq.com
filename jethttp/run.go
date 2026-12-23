package jethttp

import (
	"context"
	"errors"
	"net"
	"time"
)

// Run owns ln, serves until cancellation, and waits up to timeout for
// admitted requests to drain. A clean shutdown returns nil. A timeout
// cancels outstanding requests and returns context.DeadlineExceeded.
func (s *Server) Run(ctx context.Context, ln net.Listener, timeout time.Duration) error {
	if ln == nil {
		return net.ErrClosed
	}
	if timeout <= 0 {
		ln.Close()
		return errors.New("jethttp: shutdown timeout must be positive")
	}
	if err := ctx.Err(); err != nil {
		ln.Close()
		return err
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := s.Shutdown(drain)
		if serveErr := <-done; !errors.Is(serveErr, net.ErrClosed) {
			return errors.Join(err, serveErr)
		}
		return err
	}
}
