package shanraq

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/readhttp"
)

func publicRoutes() *Mux {
	m := nativeRoutes()
	GetBoundedJSON(m, "/catalog/{id}", func(ctx context.Context, id string) (string, error) {
		if ctx.Value(http.ServerContextKey) != nil {
			return "standard-" + id, nil
		}
		return "native-" + id, nil
	})
	return m
}

func TestPublicNativeSelection(t *testing.T) {
	m := publicRoutes()
	cfg := config.HTTP{Addr: "0.0.0.0:8080", AllowedHosts: []string{"example.test"}}
	s, err := (runOptions{}).server(cfg, m)
	if _, ok := s.(*http.Server); err != nil || !ok {
		t.Fatalf("default %T %v", s, err)
	}
	cfg.PublicNativeHTTP = true
	for _, tc := range []struct {
		o      runOptions
		routes http.Handler
	}{
		{runOptions{readOnly: true}, m},
		{runOptions{tls: new(tls.Config)}, m},
		{runOptions{}, nativeRoutes()},
		{runOptions{}, http.HandlerFunc(m.ServeHTTP)},
	} {
		if _, err := tc.o.server(cfg, tc.routes); err == nil {
			t.Errorf("accepted %T with %+v", tc.routes, tc.o)
		}
	}
	for _, hosts := range [][]string{nil, {"*"}, {"example.test", "bad/host"}} {
		cfg.AllowedHosts = hosts
		if _, err := (runOptions{}).server(cfg, m); err == nil {
			t.Errorf("accepted hosts %q", hosts)
		}
	}
}

// Advertise a non-loopback address without exposing a port on the test host.
type publicTestListener struct{ net.Listener }

func (l publicTestListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: l.Listener.Addr().(*net.TCPAddr).Port}
}

func TestPublicNativeDispatch(t *testing.T) {
	cfg := config.HTTP{Addr: "192.0.2.1:0", PublicNativeHTTP: true, AllowedHosts: []string{"example.test"}}
	m := publicRoutes()
	engine, err := (runOptions{}).server(cfg, m)
	if err != nil {
		t.Fatal(err)
	}
	s := engine.(*readhttp.Server)
	cfg.AllowedHosts[0] = "changed.test"
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := s.Serve(ln); err == nil {
		t.Fatal("accepted a listener different from the configured address")
	}
	advertised := publicTestListener{ln}
	for _, server := range []*readhttp.Server{
		{Handler: m},
		readhttp.NewNative(NewServer(m), &m.ServeMux),
		readhttp.NewMixed(NewServer(m), &m.ServeMux),
	} {
		if err := server.Serve(advertised); err == nil {
			t.Fatal("unguarded external bind")
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(advertised) }()
	defer s.Close()
	addr := ln.Addr().String()
	const get = "GET /catalog/42" + nativeHost + "\r\n"
	const cookie = "GET /catalog/42" + nativeHost + "Cookie: x=y\r\n\r\n"
	for _, wire := range []string{nativeGet, cookie} {
		c, br := sendNative(t, addr, get+wire+get)
		first := nativeReply(t, br, "GET", 200, `"native-42"`)
		second := nativeReply(t, br, "GET", 200, `"standard-42"`)
		last := nativeReply(t, br, "GET", 200, `"standard-42"`)
		if first == second || second == last || first == last {
			t.Fatal("request ID reused")
		}
		c.Close()
	}
	// The read-ahead window is not a request limit. A large request must
	// reach the standard server intact, including the pipelined suffix.
	longID := strings.Repeat("x", 2400)
	long := "GET /catalog/" + longID + nativeHost + "\r\n"
	for _, prefix := range []string{"", get} {
		c, br := sendNative(t, addr, prefix+long+get)
		if prefix != "" {
			nativeReply(t, br, "GET", 200, `"native-42"`)
		}
		nativeReply(t, br, "GET", 200, `"standard-`+longID+`"`)
		nativeReply(t, br, "GET", 200, `"standard-42"`)
		c.Close()
	}
	for _, wire := range []string{get, cookie, long} {
		c, br := sendNative(t, addr, strings.Replace(wire, "example.test", "changed.test", 1))
		nativeReply(t, br, "GET", 421, "")
		c.Close()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown blocked")
	}
}
