// Package benchhtml supplies the shared HTML benchmark.
package benchhtml

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"
)

// Run checks status, length and content on every GET against web.test.
func Run(b *testing.B, ln net.Listener, body []byte) {
	RunClients(b, ln, body, 8)
}

// RunClients partitions exactly b.N requests across independent keep-alive clients.
// Timing includes establishing sockets and reconnecting every 1,000 requests.
// Extra percentiles split first requests (including reconnects) from keep-alive
// requests after timing. The overall percentiles still include every request.
func RunClients(b *testing.B, ln net.Listener, body []byte, workers int) {
	b.Helper()
	if workers < 1 || workers > 256 {
		b.Fatal("expected 1 to 256 clients")
	}
	workers = min(workers, b.N)
	samples := make([]time.Duration, b.N)
	var ready, wg sync.WaitGroup
	start := make(chan struct{})
	addr := ln.Addr().String()
	ready.Add(workers)
	for i := range workers {
		wg.Go(func() {
			ready.Done()
			<-start
			if err := measureWeb(addr, body, samples[i*b.N/workers:(i+1)*b.N/workers]); err != nil {
				b.Error(err)
			}
		})
	}
	ready.Wait()
	b.ResetTimer()
	close(start)
	wg.Wait()
	b.StopTimer()
	b.ReportMetric(float64(workers), "clients")
	opened, reused := splitSamples(samples, workers)
	if len(opened) > 0 {
		slices.Sort(opened)
		b.ReportMetric(float64(len(opened)), "opens")
		b.ReportMetric(float64(opened[(99*len(opened)-1)/100].Nanoseconds())/1000, "open-p99-us")
	}
	if len(reused) > 0 {
		slices.Sort(reused)
		b.ReportMetric(float64(reused[(999*len(reused)-1)/1000].Nanoseconds())/1000, "reuse-p999-us")
	}
	slices.Sort(samples)
	for _, p := range []int{50, 99, 999} {
		scale := 100
		if p == 999 {
			scale = 1000
		}
		b.ReportMetric(float64(samples[(p*len(samples)-1)/scale].Nanoseconds())/1000, fmt.Sprintf("p%d-us", p))
	}
}

const requestsPerSocket = 1000

// Worker partitions can differ by one. Move first requests to the front
// without allocating a second array or recording events on the timed path.
func splitSamples(samples []time.Duration, workers int) (opened, reused []time.Duration) {
	n := 0
	for i := range workers {
		end := (i + 1) * len(samples) / workers
		for j := i * len(samples) / workers; j < end; j += requestsPerSocket {
			samples[n], samples[j] = samples[j], samples[n]
			n++
		}
	}
	return samples[:n], samples[n:]
}

func measureWeb(addr string, body []byte, samples []time.Duration) error {
	request := []byte("GET / HTTP/1.1\r\nHost: web.test\r\n\r\n")
	length := fmt.Sprintf("Content-Length: %d\r\n", len(body))
	got := make([]byte, len(body))
	var c net.Conn
	var r *bufio.Reader
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	for i := range samples {
		start := time.Now()
		if i%requestsPerSocket == 0 {
			if c != nil {
				c.Close()
			}
			conn, err := net.DialTimeout("tcp4", addr, 3*time.Second)
			if err != nil {
				return err
			}
			c = conn
			if err = c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return err
			}
			r = bufio.NewReader(c)
		}
		if _, err := c.Write(request); err != nil {
			return err
		}
		line, err := r.ReadString('\n')
		if err != nil || line != "HTTP/1.1 200 OK\r\n" {
			return fmt.Errorf("status %q (%v)", line, err)
		}
		seen := false
		for {
			line, err := r.ReadSlice('\n')
			if err != nil {
				return err
			}
			if string(line) == "\r\n" {
				break
			}
			if string(line) == length {
				seen = true
			}
		}
		if _, err := io.ReadFull(r, got); err != nil {
			return err
		}
		if !seen || !bytes.Equal(got, body) {
			return fmt.Errorf("incorrect page")
		}
		samples[i] = time.Since(start)
	}
	return nil
}
