package readhttp_test

import (
	"crypto/tls"
	"net"
	"net/http"
	"testing"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/config"
	"shanraq.com/readhttp"
)

func TestPublicNativeGuards(t *testing.T) {
	cfg := config.HTTP{Addr: "127.0.0.1:0", AllowedHosts: []string{"example.test"}}
	server := func() *http.Server { return shnrq.NewServer(http.NewServeMux()) }
	if _, err := readhttp.NewPublic(server(), cfg, nil); err == nil {
		t.Fatal("implicit public mode")
	}
	cfg.PublicNativeHTTP = true
	if _, err := readhttp.NewPublic(nil, cfg, nil); err == nil {
		t.Fatal("no server")
	}
	for _, change := range []func(*http.Server){
		func(s *http.Server) { s.ReadHeaderTimeout = 0 },
		func(s *http.Server) { s.ReadTimeout = -1 },
		func(s *http.Server) { s.WriteTimeout = 0 },
		func(s *http.Server) { s.IdleTimeout = 0 },
		func(s *http.Server) { s.MaxHeaderBytes = 0 },
		func(s *http.Server) { s.Handler = http.NotFoundHandler() },
		func(s *http.Server) { s.TLSConfig = new(tls.Config) },
	} {
		standard := server()
		change(standard)
		if _, err := readhttp.NewPublic(standard, cfg, nil); err == nil {
			t.Error("accepted an invalid public server")
		}
	}
}

func TestPublicNativeFirstByteDeadline(t *testing.T) {
	cfg := config.HTTP{Addr: "127.0.0.1:0", AllowedHosts: []string{"example.test"}, PublicNativeHTTP: true}
	standard := shnrq.NewServer(http.NewServeMux())
	standard.ReadHeaderTimeout = 100 * time.Millisecond
	s, err := readhttp.NewPublic(standard, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", cfg.Addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s.NativeBatchWrites = true
	if err := s.Serve(ln); err == nil {
		t.Fatal("accepted public batch writes")
	}
	s.NativeBatchWrites = false
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	defer func() {
		s.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Error(err)
		}
	}()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatal("unexpected response to idle socket")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("idle socket survived header timeout")
	}
}
