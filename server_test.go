package shanraq_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"shanraq.com"
)

// idleListener exercises server startup and shutdown without binding a port.
type idleListener struct {
	started, closed chan struct{}
	once            sync.Once
}

func (l *idleListener) Accept() (net.Conn, error) {
	close(l.started)
	<-l.closed
	return nil, net.ErrClosed
}
func (l *idleListener) Addr() net.Addr { return &net.TCPAddr{} }
func (l *idleListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }

func TestServe(t *testing.T) {
	for _, cancelServer := range []bool{true, false} {
		ln := &idleListener{started: make(chan struct{}), closed: make(chan struct{})}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		done := make(chan error, 1)
		go func() { done <- shanraq.Serve(ctx, ln, &http.Server{}, time.Second) }()
		<-ln.started
		if cancelServer {
			cancel()
		} else {
			ln.Close()
		}
		err := <-done
		cancel()
		if cancelServer && err != nil || !cancelServer && !errors.Is(err, net.ErrClosed) {
			t.Errorf("cancel=%t: %v", cancelServer, err)
		}
	}
}
