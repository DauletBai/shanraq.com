package shanraq

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/readhttp"
)

// One operation is a fresh TCP connection with three pipelined requests.
// Include both ends, connection setup and the permanent move to net/http.
func BenchmarkPublicHandoffTCP(b *testing.B) {
	cfg := config.HTTP{Addr: "127.0.0.1:0", PublicNativeHTTP: true, AllowedHosts: []string{"example.test"}}
	m := publicRoutes()
	s, err := readhttp.NewPublic(NewServer(planRoutes(m).handler), cfg, nil)
	if err != nil {
		b.Fatal(err)
	}
	ln, err := net.Listen("tcp4", cfg.Addr)
	if err != nil {
		b.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	defer func() {
		s.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			b.Error(err)
		}
	}()

	addr := ln.Addr().String()
	latency := make([]time.Duration, b.N)
	const workers = 128
	start := make(chan struct{})
	var clients sync.WaitGroup
	for worker := range min(workers, b.N) {
		clients.Go(func() {
			<-start
			for i := worker; i < b.N; i += workers {
				now := time.Now()
				if err := handoffTrip(addr); err != nil {
					b.Error(err)
					return
				}
				latency[i] = time.Since(now)
			}
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	close(start)
	clients.Wait()
	b.StopTimer()
	if !b.Failed() {
		slices.Sort(latency)
		b.ReportMetric(float64(latency[(99*b.N-1)/100])/1e3, "p99-us")
		b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "connections/s")
	}
}

func handoffTrip(addr string) error {
	const wire = "GET /catalog/42" + nativeHost + "\r\n" + nativeGet +
		"GET /catalog/73" + nativeHost + "Connection: close\r\n\r\n"
	c, err := net.DialTimeout("tcp4", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(c, wire); err != nil {
		return err
	}
	br := bufio.NewReader(c)
	for _, want := range []string{`"native-42"`, `"standard-42"`, `"standard-73"`} {
		r, err := http.ReadResponse(br, nil)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			return err
		}
		if r.StatusCode != http.StatusOK || string(body) != want || r.Header.Get("X-Request-ID") == "" {
			return fmt.Errorf("got %s %q, expected a monitored 200 with %s", r.Status, body, want)
		}
	}
	return nil
}
