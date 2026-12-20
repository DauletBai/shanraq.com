package readhttp

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Measure the monitored typed route over TCP, including client work. Keep
// connection setup and one warm-up round trip per client outside the timer.
func BenchmarkNativeTCP(b *testing.B) {
	for _, workers := range []int{1, 2, 4, 8, 16, 32, 64, 128, 256, 512} {
		b.Run(strconv.Itoa(workers), func(b *testing.B) {
			benchmarkNativeTCP(b, min(workers, b.N), 1, false)
		})
	}
}

// Each batch is written in one call. Latency runs from the start of
// that write to each complete response, including time behind earlier IDs.
func BenchmarkNativePipeline(b *testing.B) {
	for _, workers := range []int{8, 128} {
		for _, batch := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/batch=%t", workers, batch), func(b *testing.B) {
				benchmarkNativeTCP(b, min(workers, b.N), 16, batch)
			})
		}
	}
}

func benchmarkNativeTCP(b *testing.B, workers, depth int, batch bool) {
	h, mux := monitoredLookup()
	var transferred atomic.Bool
	standard := &http.Server{Handler: h, ConnState: func(net.Conn, http.ConnState) {
		transferred.Store(true)
	}}
	s := NewNative(standard, mux)
	s.NativeBatchWrites = batch
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	defer func() {
		s.Close()
		if err := <-done; err != nil && err != http.ErrServerClosed {
			b.Error(err)
		}
	}()
	const tail = " HTTP/1.1\r\nHost: example.test\r\nUser-Agent: test\r\n\r\n"
	wire := [2][]byte{[]byte("GET /items/42" + tail), []byte("GET /items/73" + tail)}
	want := [2]string{`{"id":"42"}`, `{"id":"73"}`}
	samples := make([]time.Duration, b.N)
	var ready, finished, clients sync.WaitGroup
	start := make(chan struct{})
	release := make(chan struct{})
	ready.Add(workers)
	finished.Add(workers)
	for worker := range workers {
		clients.Go(func() {
			c, err := net.DialTimeout("tcp4", ln.Addr().String(), 5*time.Second)
			if err != nil {
				b.Error(err)
				ready.Done()
				finished.Done()
				return
			}
			defer c.Close()
			br := bufio.NewReader(c)
			body := make([]byte, len(want[0]))
			read := func(index int) error {
				r, err := http.ReadResponse(br, nil)
				if err != nil {
					return err
				}
				defer r.Body.Close()
				if r.StatusCode != 200 || r.ContentLength != int64(len(body)) || r.Header.Get("X-Request-ID") == "" {
					return fmt.Errorf("unexpected monitored response: %s", r.Status)
				}
				if _, err := io.ReadFull(r.Body, body); err != nil {
					return err
				}
				if string(body) != want[index] {
					return fmt.Errorf("incorrect response: %q", body)
				}
				return nil
			}
			err = c.SetDeadline(time.Now().Add(time.Minute))
			if err == nil {
				_, err = c.Write(wire[1])
				if err == nil {
					err = read(1)
				}
			}
			var packets [2][]byte
			for first := range packets {
				for j := range depth {
					packets[first] = append(packets[first], wire[(first+j)%2]...)
				}
			}
			ready.Done()
			<-start
			index := 0
			for i := worker; err == nil && i < b.N; {
				count := min(depth, 1+(b.N-1-i)/workers)
				now := time.Now()
				_, err = c.Write(packets[index][:count*len(wire[0])])
				for j := 0; j < count && err == nil; j++ {
					err = read(index)
					samples[i] = time.Since(now)
					index ^= 1
					i += workers
				}
			}
			finished.Done()
			<-release
			if err != nil {
				b.Error(err)
			}
		})
	}
	ready.Wait()
	b.ResetTimer()
	close(start)
	finished.Wait()
	b.StopTimer()
	close(release)
	clients.Wait()
	if transferred.Load() {
		b.Fatal("request transferred to net/http")
	}
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(999*b.N-1)/1000])/1e3, "p99.9-us")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "req/s")
	for _, p := range []int{50, 95, 99} {
		b.ReportMetric(float64(samples[(p*b.N-1)/100])/1e3, fmt.Sprintf("p%d-us", p))
	}
}

// Exercise both edges during admission and teardown independently of
// machine speed. A zero scheduler width represents an ineligible listener.
func TestReadSchedulingWindow(t *testing.T) {
	for _, tc := range []struct {
		width, first, last int
	}{
		{0, 0, 0},
		{1, 0, 0},
		{2, 6, 15},
		{4, 12, 15},
		{8, 0, 0},
	} {
		s := Server{procs: tc.width, active: make(map[*connection]struct{})}
		check := func() {
			t.Helper()
			s.updateConnections()
			n := len(s.active)
			want := n > 0 && n >= tc.first && n <= tc.last
			if got := s.yieldRead.Load(); got != want {
				t.Fatalf("width=%d sockets=%d yield=%t want %t", tc.width, n, got, want)
			}
		}
		for range 20 {
			s.active[&connection{}] = struct{}{}
			check()
		}
		for c := range s.active {
			delete(s.active, c)
			check()
		}
	}
}
