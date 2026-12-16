package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

func (cfg config) major() int {
	if cfg.Protocol == "h2" {
		return 2
	}
	return 1
}

func (cfg config) alpn() string {
	if cfg.Protocol == "h2" {
		return "h2"
	}
	return "http/1.1"
}

// Each ClientConn owns one TLS connection outside the Transport pool.
// RoundTrip queues on that connection rather than opening another socket.
func (cfg config) opener(addr string, dial func(context.Context) (net.Conn, error)) func(context.Context) (client, error) {
	if cfg.Protocol == "" {
		return rawOpener(dial)
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(cfg.major() == 1)
	protocols.SetHTTP2(cfg.major() == 2)
	tr := &http.Transport{
		Protocols: protocols, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
		DialTLSContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if target != addr {
				return nil, fmt.Errorf("unexpected TLS target %q", target)
			}
			return dial(ctx)
		},
	}
	return func(ctx context.Context) (client, error) {
		cc, err := tr.NewClientConn(ctx, "https", addr)
		if err != nil {
			return client{}, err
		}
		return client{cc: cc}, nil
	}
}

type activeKey struct{}

// Count overlapping handlers on one physical connection. The
// sampling endpoint is separate and never enters this handler.
type concurrencyProbe struct {
	peak    atomic.Int64
	timings *handlerTimings
}

func (*concurrencyProbe) connection(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, activeKey{}, new(atomic.Int64))
}

func (p *concurrencyProbe) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active := r.Context().Value(activeKey{}).(*atomic.Int64)
		n := active.Add(1)
		defer active.Add(-1)
		for old := p.peak.Load(); n > old; old = p.peak.Load() {
			if p.peak.CompareAndSwap(old, n) {
				break
			}
		}
		if p.timings != nil {
			start := time.Now()
			next.ServeHTTP(w, r)
			p.timings.record(n, time.Since(start))
			return
		}
		next.ServeHTTP(w, r)
	})
}
