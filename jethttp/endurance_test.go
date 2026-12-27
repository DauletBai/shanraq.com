//go:build shanraq_soak

package jethttp_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

// Exercise one listener and one set of healthy sockets across all samples.
// Keep the injected disconnects and the subsequent canaries out of GET rates.
func TestReleaseEndurance(t *testing.T) {
	minutes, err := strconv.Atoi(os.Getenv("JETHTTP_MINUTES"))
	if err != nil || minutes < 1 || minutes > 1440 {
		t.Fatal("set JETHTTP_MINUTES to 1..1440")
	}
	s, addr, stopped := start(t, jethttp.Config{AllowAnonymous: true}, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		return jethttp.JSON(200, in.ParamString())
	})
	base := runtime.NumGoroutine()
	t.Logf("go=%s arch=%s/%s procs=%d minutes=%d base=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), minutes, base)
	idle := func(phase string) uint64 {
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > base && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		n := runtime.NumGoroutine()
		t.Logf("phase=%s idle_goroutines=%d live_heap_bytes=%d", phase, n, m.HeapAlloc)
		if n > base {
			t.Fatal("connections did not drain")
		}
		return m.HeapAlloc
	}
	soakWave(t, addr, 8, 5*time.Second)
	warm := idle("before")
	runEndurance(t, addr, minutes*2)
	if idle("drained") > warm+8<<20 {
		t.Fatal("retained more than 8 MiB after drain")
	}
	soakWave(t, addr, 8, 5*time.Second)
	idle("after")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := wait(t, stopped); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func runEndurance(t *testing.T, addr string, windows int) {
	var peers []net.Conn
	defer func() {
		for _, c := range peers {
			c.Close()
		}
	}()
	for range 480 {
		c, err := net.DialTimeout("tcp4", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		peers = append(peers, c)
	}
	var verified atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if err := abortAndReconnect(addr, verified.Load()%2 == 0); err != nil {
					t.Errorf("reconnect: %v", err)
					return
				}
				verified.Add(1)
			}
		}
	}()
	defer func() {
		close(stop)
		<-done
		t.Logf("verified_reconnects=%d", verified.Load())
	}()
	var last uint64
	for i := 1; i <= windows; i++ {
		soakWindow(t, peers, 30*time.Second)
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		count := verified.Load()
		t.Logf("window=%d reconnects=%d goroutines=%d heap_bytes=%d gc_total=%d", i, count-last, runtime.NumGoroutine(), m.HeapAlloc, m.NumGC)
		if count <= last {
			t.Fatal("no reconnect progress")
		}
		last = count
	}
}

// Alternate between leaving a partial request and abandoning a complete one.
// Require a valid response on a fresh socket after each abortive close.
func abortAndReconnect(addr string, partial bool) error {
	c, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	if err := c.(*net.TCPConn).SetLinger(0); err != nil {
		return err
	}
	req := get
	if partial {
		req = get[:len(get)-2]
	}
	if _, err := c.Write([]byte(req)); err != nil {
		return err
	}
	if err := c.Close(); err != nil {
		return err
	}
	next, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		return err
	}
	defer next.Close()
	if err := next.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	if _, err := next.Write([]byte("GET /books/9000 HTTP/1.1\r\nHost: example.test\r\n\r\n")); err != nil {
		return err
	}
	return soakReply(bufio.NewReader(next), `"9000"`)
}
