package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"shanraq.com"
)

func TestSocketCounts(t *testing.T) {
	for _, tt := range []struct {
		protocol    string
		count, want int
	}{
		{"", 0, 8}, {"h1", 0, 8}, {"h2", 0, 1}, {"h2", 3, 3}, {"h2", 8, 8},
		{"h2", 9, 0}, {"h2", -1, 0}, {"h1", 1, 0}, {"", 1, 0}, {"h3", 1, 0},
	} {
		cfg := config{Protocol: tt.protocol, Connections: tt.count, Workers: 8, Rate: 1000, Windows: 1}
		if err := cfg.validate(); (err != nil) != (tt.want == 0) || (err == nil && cfg.sockets() != tt.want) {
			t.Errorf("%+v returned %d, %v", tt, cfg.sockets(), err)
		}
	}
}

// Cancel a stream while a second is in flight. The second must complete
// and a third request must reuse the same socket.
func TestMultiplexAndCancel(t *testing.T) {
	var probe concurrencyProbe
	entered := make(chan struct{})
	overlap := make(chan struct{}, 1)
	canceled := make(chan struct{})
	srv := shanraq.NewServer(probe.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/items/42" {
			close(entered)
			<-r.Context().Done()
			close(canceled)
			return
		}
		overlap <- struct{}{}
		select {
		case <-canceled:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "concurrent-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(items[1].body)
	})))
	srv.ConnContext = probe.connection
	pair, tc := testPair(t)
	srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}}
	srv.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: 8}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	served := make(chan error, 1)
	go func() { served <- shanraq.ServeTLS(ctx, ln, srv, "", "", 2*time.Second) }()
	addr := ln.Addr().String()
	tc.NextProtos = []string{"h2"}
	cfg := config{Protocol: "h2", Workers: 2, JSON: true}
	c, err := cfg.opener(addr, func(ctx context.Context) (net.Conn, error) {
		d := tls.Dialer{Config: tc}
		return d.DialContext(ctx, "tcp", addr)
	})(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	slow, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	other := c
	c.buf = make([]byte, 128)
	other.buf = make([]byte, 128)
	go func() { done <- cfg.request(slow, c, 0) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second := make(chan error, 1)
	go func() { second <- cfg.request(ctx, other, 1) }()
	select {
	case <-overlap:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := probe.peak.Load(); got != 2 {
		t.Fatalf("expected two active streams, got %d", got)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("stream cancellation: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("concurrent stream: %v", err)
	}
	if err := cfg.request(ctx, other, 1); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestProtocolWorkloads(t *testing.T) {
	for _, backend := range []string{"read", "direct", "typed-read", "typed-standard"} {
		for _, protocol := range []string{"h1", "h2"} {
			t.Run(backend+"/"+protocol, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				ln, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				pair, tc := testPair(t)
				done := make(chan error, 1)
				go func() { done <- serveEdge(ctx, ln, pair, edgeOptions{backend: backend, pooled: backend != "direct"}) }()
				addr := ln.Addr().String()
				cfg := config{Protocol: protocol, Workers: 1}
				tc.NextProtos = []string{cfg.alpn()}
				c, err := cfg.opener(addr, func(ctx context.Context) (net.Conn, error) {
					d := tls.Dialer{Config: tc}
					return d.DialContext(ctx, "tcp4", addr)
				})(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer c.close()
				c.buf = make([]byte, largeSize)
				for _, mode := range []config{{JSON: true}, {Text: true}, {Mixed: true}} {
					if typedBackend(backend) && !mode.JSON {
						continue
					}
					mode.Protocol = protocol
					mode.Workers = 1
					for i := range 2 {
						if err := mode.request(ctx, c, i); err != nil {
							t.Fatal(err)
						}
					}
				}
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
