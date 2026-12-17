package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/readhttp"
)

// Run alone. HeapAlloc covers both ends of the connection and the Go runtime.
// Compare a long request with the two short controls on the same sockets.
func TestIdleRequestMemory(t *testing.T) {
	if os.Getenv("SHANRAQ_IDLE_MEMORY") != "1" {
		t.Skip("opt-in process-wide heap measurement")
	}
	const clients = 64
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	idle := make(chan struct{}, clients)
	srv := shanraq.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateIdle {
			idle <- struct{}{}
		}
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	defer func() {
		srv.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Error(err)
		}
	}()
	var conns [clients]net.Conn
	var readers [clients]*bufio.Reader
	for i := range conns {
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i], readers[i] = c, bufio.NewReader(c)
	}
	measure := func(method string, size int) int64 {
		t.Helper()
		wire := method + " /?q=" + strings.Repeat("a", size) + " HTTP/1.1\r\nHost: example.test\r\n\r\n"
		for i, c := range conns {
			if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(c, wire); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(readers[i], &http.Request{Method: method})
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent || resp.Close {
				t.Fatalf("%s: %s, close=%t", method, resp.Status, resp.Close)
			}
			select {
			case <-idle:
			case <-time.After(3 * time.Second):
				t.Fatal("connection did not become idle")
			}
		}
		runtime.GC()
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return int64(stats.HeapAlloc)
	}
	for _, method := range []string{"GET", "POST", "HEAD", "CUSTOM"} {
		before := measure(method, 32)
		long := measure(method, 60<<10)
		after := measure(method, 32)
		t.Logf("%s: %d / %d / %d B, delta %d B across %d idle connections", method, before, long, after, long-(before+after)/2, clients)
	}
}

// BenchmarkProductionHTTP includes the client, TCP, host policy, request
// IDs, metrics and an ordinary JSON route. Cold starts a new server per operation.
func BenchmarkProductionHTTP(b *testing.B) {
	benchmarkProductionHTTP(b, func() *shanraq.Mux { return shanraqRoutes(nil) }, "Standard", "Read")
}

func BenchmarkTypedProductionHTTP(b *testing.B) {
	benchmarkProductionHTTP(b, lookupMux, "Standard", "Read", "Native")
}

func benchmarkProductionHTTP(b *testing.B, routes func() *shanraq.Mux, engines ...string) {
	for _, engine := range engines {
		b.Run(engine, func(b *testing.B) {
			b.Run("Cold", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					addr, stop := productionServer(b, engine, routes())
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
					addr, stop := productionServer(b, engine, routes())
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

func productionServer(b *testing.B, engine string, routes *shanraq.Mux) (string, func()) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}
	h := shanraq.Handler(cfg, routes)
	var srv interface {
		Serve(net.Listener) error
		Close() error
	}
	switch engine {
	case "Native":
		srv = readhttp.NewNative(shanraq.NewServer(h), &routes.ServeMux)
	case "Read":
		srv = &readhttp.Server{Handler: h}
	default:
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
