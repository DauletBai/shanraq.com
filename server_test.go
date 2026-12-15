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

func TestActiveRequestShutdown(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "drain", true: "deadline"}[force], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			started, stopping, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			server := shanraq.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				close(started)
				select {
				case <-release:
					w.WriteHeader(http.StatusNoContent)
				case <-r.Context().Done():
				}
			}))
			server.RegisterOnShutdown(func() { close(stopping) })
			grace := 2 * time.Second
			if force {
				grace = 20 * time.Millisecond
			}
			done := make(chan error, 1)
			go func() { done <- shanraq.Serve(ctx, ln, server, grace) }()
			response := make(chan int, 1)
			go func() {
				client := http.Client{Timeout: 5 * time.Second}
				res, err := client.Get("http://" + ln.Addr().String() + "/")
				if err != nil {
					response <- 0
					return
				}
				res.Body.Close()
				response <- res.StatusCode
			}()
			wait := func(ch <-chan struct{}) {
				t.Helper()
				select {
				case <-ch:
				case <-time.After(6 * time.Second):
					t.Fatal("server did not progress")
				}
			}
			wait(started)
			cancel()
			wait(stopping)
			if !force {
				close(release)
			}
			err = <-done
			wait(finished)
			status := <-response
			if force {
				if !errors.Is(err, context.DeadlineExceeded) || status != 0 {
					t.Fatal(err, status)
				}
			} else if err != nil || status != http.StatusNoContent {
				t.Fatal(err, status)
			}
		})
	}
}

func TestServeTLSSetupFailure(t *testing.T) {
	ln := &idleListener{started: make(chan struct{}), closed: make(chan struct{})}
	s := shanraq.NewServer(http.NotFoundHandler())
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	if err := shanraq.ServeTLS(ctx, ln, s, "", "", time.Second); err == nil {
		t.Fatal("accepted missing certificate")
	}
	select {
	case <-ln.closed:
	default:
		t.Fatal("listener still open after certificate failure")
	}
}
