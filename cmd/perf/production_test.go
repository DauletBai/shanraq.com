package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/readhttp"
)

// BenchmarkProductionHTTP includes the client, TCP, host policy, request
// IDs, metrics and typed route. Cold starts a new server per operation.
func BenchmarkProductionHTTP(b *testing.B) {
	for _, engine := range []string{"Standard", "Read"} {
		b.Run(engine, func(b *testing.B) {
			b.Run("Cold", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					addr, stop := productionServer(b, engine)
					err := exerciseBackend(addr, "", nil)
					stop()
					if err != nil {
						b.Fatal(err)
					}
				}
			})
			for _, scenario := range []struct{ name, extra string }{
				{"Warm", ""}, {"WarmCookie", "Cookie: session=sample\r\n"},
			} {
				b.Run(scenario.name, func(b *testing.B) {
					addr, stop := productionServer(b, engine)
					defer stop()
					b.ReportAllocs()
					b.ResetTimer()
					b.RunParallel(func(pb *testing.PB) {
						if err := exerciseBackend(addr, scenario.extra, pb); err != nil {
							b.Error(err)
						}
					})
					b.StopTimer()
					b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "req/s")
				})
			}
		})
	}
}

func productionServer(b *testing.B, engine string) (string, func()) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}
	h := shanraq.Handler(cfg, shanraqRoutes(nil))
	var srv interface {
		Serve(net.Listener) error
		Close() error
	}
	if engine == "Read" {
		srv = &readhttp.Server{Handler: h}
	} else {
		srv = shanraq.NewServer(h)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	return ln.Addr().String(), func() {
		srv.Close()
		if err := <-done; err != http.ErrServerClosed {
			b.Fatalf("Serve returned %v", err)
		}
	}
}

func exerciseBackend(addr, extra string, pb *testing.PB) error {
	c, err := net.DialTimeout("tcp4", addr, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		return err
	}
	br := bufio.NewReader(c)
	req := []byte("GET /items/42 HTTP/1.1\r\nHost: example.test\r\nAccept: application/json\r\n" + extra + "\r\n")
	last := ""
	for pb == nil || pb.Next() {
		if _, err = c.Write(req); err != nil {
			return err
		}
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		id := resp.Header.Get("X-Request-Id")
		if err != nil || resp.StatusCode != 200 || string(body) != `{"id":"42"}` ||
			resp.Header.Get("Content-Type") != "application/json" ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			resp.Header.Get("Content-Security-Policy") == "" || id == "" || id == last {
			return fmt.Errorf("invalid production response: %v %q %v", resp.Header, body, err)
		}
		if pb == nil {
			return nil
		}
		last = id
	}
	return nil
}
