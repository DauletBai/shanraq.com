package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/config"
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
	payload := strings.Repeat("x", size-2)
	mux := new(shanraq.Mux)
	mux.Handle("GET /data", shanraq.JSON(http.StatusOK, func(*http.Request) (string, error) { return payload, nil }))
	return mux, workload{name: "payload", path: "/data", media: "application/json", want: `"` + payload + `"`}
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
