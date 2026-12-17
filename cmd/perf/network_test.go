package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/readhttp"
)

// Count calls at the server connection boundary, independently of the
// timed runs. A net.Conn call can involve zero or more kernel calls.
type countedListener struct {
	net.Listener
	accepts, reads, dataReads, writes, bytes atomic.Int64
}

func (l *countedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.accepts.Add(1)
	return &countedConn{c, l}, nil
}

type countedConn struct {
	net.Conn
	counts *countedListener
}

func (c *countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.counts.reads.Add(1)
	if n > 0 {
		c.counts.dataReads.Add(1)
	}
	return n, err
}

func (c *countedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.counts.writes.Add(1)
	c.counts.bytes.Add(int64(n))
	return n, err
}

func networkJSON(size int) (http.Handler, workload) {
	return networkStatus(http.StatusOK, size)
}

func networkStatus(status, size int) (http.Handler, workload) {
	payload := strings.Repeat("x", size-2)
	mux := new(shanraq.Mux)
	mux.Handle("GET /data", shanraq.JSON(status, func(*http.Request) (string, error) { return payload, nil }))
	return mux, workload{name: "payload", path: "/data", media: "application/json", want: `"` + payload + `"`}
}

// Keep the concrete TCP connection visible to the server. Wrapping it in
// countedConn would disable scatter/gather writes and change the result.
func networkExchange(t testing.TB, engine string, status, size int) func() {
	t.Helper()
	mux, test := networkStatus(status, size)
	h := shanraq.Handler(config.HTTP{Production: true, AllowedHosts: []string{"example.test"}}, mux)
	var srv server = shanraq.NewServer(h)
	if engine == "Read" {
		srv = &readhttp.Server{Handler: h}
	}
	cases, stop, err := start(target{engine, srv, []workload{test}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	u, err := url.Parse(cases[0].url)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp4", u.Host, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	wire := []byte("GET /data HTTP/1.1\r\nHost: example.test\r\nAccept: application/json\r\n\r\n")
	buf := make([]byte, size)
	lastID := ""
	return func() {
		if n, err := c.Write(wire); err != nil || n != len(wire) {
			t.Fatalf("request write: %d, %v", n, err)
		}
		r, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := io.ReadFull(r.Body, buf)
		_, end := io.ReadFull(r.Body, buf[:1])
		closeErr := r.Body.Close()
		id := r.Header.Get("X-Request-Id")
		if readErr != nil || end != io.EOF || closeErr != nil || string(buf) != test.want ||
			r.StatusCode != status || r.Close || id == "" || id == lastID ||
			r.Header.Get("Content-Type") != test.media || r.Header.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("invalid reply: %s, read %v, end %v, close %v", r.Status, readErr, end, closeErr)
		}
		lastID = id
	}
}

func TestNetworkTransport(t *testing.T) {
	for _, engine := range []string{"Standard", "Read"} {
		for _, tc := range []struct{ status, size int }{
			{200, 128}, {200, 4096}, {200, 8192}, {200, 16384}, {200, 65536},
			{201, 16384}, {202, 16384},
		} {
			t.Run(fmt.Sprintf("%s-%d-%d", engine, tc.status, tc.size), func(t *testing.T) {
				exchange := networkExchange(t, engine, tc.status, tc.size)
				for range 64 {
					exchange()
				}
			})
		}
	}
}

// The first verified exchange excludes setup and TCP connect. Keep traces
// off during timing. Use a fixed iteration count for comparable tails.
func BenchmarkNetworkTransfer(b *testing.B) {
	for _, status := range []int{200, 201, 202} {
		b.Run(fmt.Sprintf("status=%d", status), func(b *testing.B) {
			exchange := networkExchange(b, "Standard", status, 16<<10)
			start := time.Now()
			exchange()
			first := time.Since(start)
			latency := make([]time.Duration, b.N)
			b.ResetTimer()
			for i := range b.N {
				start := time.Now()
				exchange()
				latency[i] = time.Since(start)
			}
			b.StopTimer()
			s := summarize(latency, b.Elapsed())
			b.ReportMetric(float64(first)/1e3, "first-us")
			b.ReportMetric(s.P99, "p99-us")
			b.ReportMetric(s.RPS, "req/s")
		})
	}
}

func TestNetworkIO(t *testing.T) {
	const requests = 64
	for _, size := range []int{128, 4096, 8192, 16384, 65536} {
		t.Run(fmt.Sprintf("bytes=%d", size), func(t *testing.T) {
			h, test := networkJSON(size)
			s := httptest.NewUnstartedServer(nil)
			l := &countedListener{Listener: s.Listener}
			s.Listener = l
			s.Config = shanraq.NewServer(shanraq.Handler(config.HTTP{}, h))
			s.Start()
			c := activeCase{url: s.URL + test.path, test: test}
			client := s.Client()
			client.Timeout = 5 * time.Second
			for range requests {
				if err := c.request(t.Context(), client); err != nil {
					s.Close()
					t.Fatal(err)
				}
			}
			client.CloseIdleConnections()
			s.Close()
			if l.accepts.Load() != 1 || l.dataReads.Load() < requests || l.bytes.Load() < int64(size*requests) {
				t.Fatalf("unexpected connections, reads or bytes: %d %d %d", l.accepts.Load(), l.dataReads.Load(), l.bytes.Load())
			}
			t.Logf("body=%d requests=%d reads=%d data_reads=%d writes=%d wire_bytes=%d",
				size, requests, l.reads.Load(), l.dataReads.Load(), l.writes.Load(), l.bytes.Load())
		})
	}
}

func BenchmarkNetworkIO(b *testing.B) {
	for _, size := range []int{16384, 65536} {
		for _, clients := range []int{1, 32} {
			b.Run(fmt.Sprintf("bytes=%d/clients=%d", size, clients), func(b *testing.B) {
				h, test := networkJSON(size)
				benchmarkHTTP(b, clients, h, test)
			})
		}
	}
}
