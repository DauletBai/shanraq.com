package tcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/jethttp"
)

type scriptedListener struct {
	accept func() (net.Conn, error)
}

func (l scriptedListener) Accept() (net.Conn, error) { return l.accept() }
func (scriptedListener) Close() error                { return nil }
func (scriptedListener) Addr() net.Addr              { return &net.TCPAddr{} }

func acceptError(errno syscall.Errno) error {
	return &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept", errno)}
}

func TestAcceptRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, first := net.Pipe()
		b, second := net.Pipe()
		defer first.Close()
		defer second.Close()
		s := &Server{NewHandler: func(context.Context) Handler {
			return func(jethttp.Request) Reply {
				return Reply{Status: 204, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
			}
		}}
		defer s.Close()
		fatal := acceptError(syscall.EINVAL)
		delays := []int{5, 10, 20, 40, 80, 160, 320, 640, 1000, 1000}
		var calls []time.Time
		ln := scriptedListener{func() (net.Conn, error) {
			calls = append(calls, time.Now())
			switch len(calls) {
			case 1:
				return a, nil
			case len(delays) + 2:
				return b, nil
			case len(delays) + 3:
				return nil, acceptError(syscall.ENFILE)
			case len(delays) + 4:
				return nil, fatal
			default:
				return nil, acceptError(syscall.EMFILE)
			}
		}}
		done := make(chan error, 1)
		go func() { done <- s.Serve(ln) }()
		synctest.Wait()
		// Ten retries, including two at the cap. The first connection
		// must remain usable while admission recovers.
		for _, ms := range delays {
			time.Sleep(time.Duration(ms) * time.Millisecond)
			synctest.Wait()
		}
		for _, peer := range []net.Conn{first, second} {
			if _, err := io.WriteString(peer, "GET /a HTTP/1.1\r\nHost: example.test\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(peer).ReadString('\n')
			if err != nil || !strings.HasPrefix(line, "HTTP/1.1 204 ") {
				t.Fatalf("%q %v", line, err)
			}
		}
		if err := <-done; !errors.Is(err, fatal) {
			t.Fatalf("fatal error lost: %v", err)
		}
		if want := len(delays) + 4; len(calls) != want {
			t.Fatalf("got %d accepts, want %d", len(calls), want)
		}
		// A successful accept resets the next retry to the minimum delay.
		for i, ms := range append(delays, 0, 5) {
			if d := calls[i+2].Sub(calls[i+1]); d != time.Duration(ms)*time.Millisecond {
				t.Fatalf("retry %d: %v", i, d)
			}
		}
	})
}

func TestShutdownInterruptsAcceptRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, peer := net.Pipe()
		defer peer.Close()
		release := make(chan struct{})
		s := &Server{NewHandler: func(ctx context.Context) Handler {
			return func(jethttp.Request) Reply {
				select {
				case <-release:
				case <-ctx.Done():
				}
				return Reply{Status: 204, ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
			}
		}}
		defer s.Close()
		next := c
		ln := scriptedListener{func() (net.Conn, error) {
			if next != nil {
				next = nil
				return c, nil
			}
			return nil, acceptError(syscall.EMFILE)
		}}
		done := make(chan error, 1)
		go func() { done <- s.Serve(ln) }()
		if _, err := io.WriteString(peer, "GET /a HTTP/1.1\r\nHost: example.test\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		drained := make(chan error, 1)
		go func() { drained <- s.Shutdown(context.Background()) }()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, net.ErrClosed) {
				t.Fatal(err)
			}
		default:
			t.Fatal("accept retry blocked shutdown")
		}
		close(release)
		data, err := io.ReadAll(peer)
		if err != nil || !strings.Contains(string(data), "Connection: close\r\n") {
			t.Fatalf("drain: %q %v", data, err)
		}
		if err := <-drained; err != nil {
			t.Fatal(err)
		}
	})
}
