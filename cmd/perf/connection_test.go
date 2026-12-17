package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/readhttp"
)

// Run in isolation. The heap delta includes both endpoints, Go stacks are
// excluded. Allocate the client's payload buffers before the baseline.
func TestConnectionBuffers(t *testing.T) {
	if os.Getenv("SHANRAQ_CONNECTION_BUFFERS") != "1" {
		t.Skip("opt-in process-wide heap measurement")
	}
	for _, engine := range []string{"Standard", "Read"} {
		for _, size := range []int{128, 24 << 10, 48 << 10} {
			t.Run(fmt.Sprintf("%s/%d", engine, size), func(t *testing.T) { connectionBuffers(t, engine, size) })
		}
	}
}

func connectionBuffers(t *testing.T, engine string, size int) {
	const sockets = 96
	payload := bytes.Repeat([]byte("x"), size)
	length := strconv.Itoa(size)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", length)
		if n, err := w.Write(payload); err != nil || n != size {
			t.Errorf("server write: %d, %v", n, err)
		}
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var srv interface {
		Serve(net.Listener) error
		Shutdown(context.Context) error
	}
	if engine == "Read" {
		srv = &readhttp.Server{Handler: handler}
	} else {
		srv = shanraq.NewServer(handler)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := <-done; err != http.ErrServerClosed {
			t.Error(err)
		}
	}()
	type client struct {
		net.Conn
		reader *bufio.Reader
		body   []byte
	}
	cs := make([]client, sockets)
	for i := range cs {
		cs[i].body = make([]byte, size)
	}
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return int64(stats.HeapAlloc)
	}
	base := heap()
	for i := range cs {
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		cs[i].Conn, cs[i].reader = c, bufio.NewReader(c)
	}
	request := []byte("GET /data HTTP/1.1\r\nHost: example.test\r\n\r\n")
	wave := func(rounds int) []time.Duration {
		times := make([]time.Duration, len(cs)*rounds)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, c := range cs {
			wg.Go(func() {
				<-start
				if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Error(err)
					return
				}
				for j := range rounds {
					now := time.Now()
					if _, err := c.Write(request); err != nil {
						t.Error(err)
						return
					}
					resp, err := http.ReadResponse(c.reader, nil)
					if err != nil {
						t.Error(err)
						return
					}
					_, err = io.ReadFull(resp.Body, c.body)
					closeErr := resp.Body.Close()
					times[i*rounds+j] = time.Since(now)
					if err != nil || closeErr != nil || resp.StatusCode != 200 || resp.ContentLength != int64(size) || resp.Close || !bytes.Equal(c.body, payload) {
						t.Errorf("invalid response %s, length %d, read %v, close %v", resp.Status, resp.ContentLength, err, closeErr)
						return
					}
				}
			})
		}
		close(start)
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
		slices.Sort(times)
		return times
	}
	// Give the accept loop time to start each connection worker. Use the
	// same pause and collection policy before and after the requests.
	const pause = 100 * time.Millisecond
	time.Sleep(pause)
	pending := heap() - base
	first := wave(1)
	warm := wave(12)
	time.Sleep(pause)
	idle := heap() - base
	resume := wave(1)
	t.Logf("%s size=%d clients=%d pending_B=%d idle_B=%d first_p50_us=%d warm_p50_us=%d warm_p99_us=%d resume_p50_us=%d resume_max_us=%d",
		engine, size, sockets, pending, idle,
		first[len(first)/2].Microseconds(), warm[len(warm)/2].Microseconds(), warm[(99*len(warm)-1)/100].Microseconds(),
		resume[len(resume)/2].Microseconds(), resume[len(resume)-1].Microseconds())
}
