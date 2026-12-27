//go:build shanraq_soak

package jethttp_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

// Use a dedicated process. Both the driver and server contribute to the heap,
// goroutine count and CPU time. Never use these rates for framework rankings.
func TestReleaseSoak(t *testing.T) {
	s, addr, stopped := start(t, jethttp.Config{AllowAnonymous: true}, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		return jethttp.JSON(200, in.ParamString())
	})
	t.Logf("go=%s arch=%s/%s procs=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	base := runtime.NumGoroutine()
	var warm uint64
	for i, clients := range []int{8, 128, 512, 512, 512, 8} {
		duration := 5 * time.Second
		if clients == 512 {
			duration = 40 * time.Second
		}
		soakWave(t, addr, clients, duration)
		// Wait for peer EOF processing before comparing quiescent samples.
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > base && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		runtime.GC()
		runtime.GC() // clear idle pools
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		n := runtime.NumGoroutine()
		t.Logf("wave=%d idle_goroutines=%d base=%d live_heap_bytes=%d gc_total=%d", i+1, n, base, m.HeapAlloc, m.NumGC)
		if n > base {
			t.Fatal("goroutines did not drain")
		}
		if i == 2 {
			warm = m.HeapAlloc
		}
		// A coarse retention alarm after the first full wave, not a leak proof.
		if warm > 0 && m.HeapAlloc > warm+(8<<20) {
			t.Fatal("more than 8 MiB retained above the warmed idle heap")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := wait(t, stopped); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

type soakStats struct {
	bins  [2048]uint64
	count uint64
	worst time.Duration
}

const resolution = 50 * time.Microsecond

func (s *soakStats) percentile(permille uint64) string {
	var cumulative uint64
	for i, count := range s.bins {
		cumulative += count
		if cumulative*1000 >= s.count*permille {
			if i == len(s.bins)-1 {
				return fmt.Sprintf(">=%v", time.Duration(i)*resolution)
			}
			return fmt.Sprintf("<%v", time.Duration(i+1)*resolution)
		}
	}
	panic("invalid histogram")
}

func soakWave(t *testing.T, addr string, clients int, duration time.Duration) {
	conns := make([]net.Conn, 0, clients)
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for range clients {
		c, err := net.DialTimeout("tcp4", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	soakWindow(t, conns, duration)
}

// Reuse the exact same sockets for consecutive endurance windows.
func soakWindow(t *testing.T, conns []net.Conn, duration time.Duration) {
	clients := len(conns)
	stats := make([]soakStats, clients)
	var workers sync.WaitGroup
	start := make(chan struct{})
	var end time.Time
	for i, c := range conns {
		workers.Go(func() {
			key := fmt.Sprintf("%04d", 1000+i)
			req := []byte("GET /books/" + key + " HTTP/1.1\r\nHost: example.test\r\n\r\n")
			want := `"` + key + `"`
			br := bufio.NewReader(c)
			s := &stats[i]
			<-start
			if err := c.SetDeadline(end.Add(5 * time.Second)); err != nil {
				t.Error(err)
				return
			}
			for time.Now().Before(end) {
				at := time.Now()
				if _, err := c.Write(req); err != nil {
					t.Error(err)
					return
				}
				if err := soakReply(br, want); err != nil {
					t.Errorf("client %d: %v", i, err)
					return
				}
				d := time.Since(at)
				s.bins[min(int(d/resolution), len(s.bins)-1)]++
				s.worst = max(s.worst, d)
				s.count++
			}
		})
	}
	at := time.Now()
	end = at.Add(duration)
	close(start)
	workers.Wait()
	elapsed := time.Since(at)
	if t.Failed() {
		t.FailNow()
	}
	var all soakStats
	for _, s := range stats {
		if s.count == 0 {
			t.Fatal("starved connection")
		}
		for i, n := range s.bins {
			all.bins[i] += n
		}
		all.worst = max(all.worst, s.worst)
		all.count += s.count
	}
	t.Logf("start=%s clients=%d elapsed=%v checked=%d req_s=%.0f p99=%s p999=%s max=%v",
		at.UTC().Format(time.RFC3339Nano), clients, elapsed, all.count, float64(all.count)/elapsed.Seconds(),
		all.percentile(990), all.percentile(999), all.worst)
}

// The fixture always returns a six-byte JSON string on a persistent connection.
func soakReply(r *bufio.Reader, want string) error {
	line, err := r.ReadSlice('\n')
	if err != nil {
		return err
	}
	if string(line) != "HTTP/1.1 200 OK\r\n" {
		return fmt.Errorf("unexpected status %q", line)
	}
	length := false
	for {
		line, err = r.ReadSlice('\n')
		if err != nil {
			return err
		}
		if string(line) == "\r\n" {
			break
		}
		if bytes.HasPrefix(line, []byte("Content-Length:")) {
			if length || string(line) != "Content-Length: 6\r\n" {
				return fmt.Errorf("unexpected length %q", line)
			}
			length = true
		}
	}
	var body [6]byte
	if _, err := io.ReadFull(r, body[:]); err != nil {
		return err
	}
	if !length || string(body[:]) != want {
		return fmt.Errorf("unexpected reply %q for %s", body, want)
	}
	return nil
}

// Hold all action slots while the rest of the connection budget sends work.
// After rejecting the excess, the same server must serve every admitted peer again.
func TestReleaseOverload(t *testing.T) {
	const admitted, excess = 128, 384
	entered := make(chan struct{}, admitted)
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	_, addr, _ := start(t, jethttp.Config{
		AllowAnonymous: true, MaxInFlight: admitted, RequestTimeout: 15 * time.Second,
	}, func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
		select {
		case <-release:
		default:
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return jethttp.Reply{}
			}
		}
		return jethttp.JSON(200, true)
	})
	open := func() net.Conn {
		c := dial(t, addr)
		if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		write(t, c, get)
		return c
	}
	var active [admitted]net.Conn
	for i := range active {
		active[i] = open()
	}
	for range active {
		wait(t, entered)
	}
	var rejected [excess]net.Conn
	for i := range rejected {
		rejected[i] = open()
	}
	for _, c := range rejected {
		br := bufio.NewReader(c)
		r, body := read(t, br, "GET", 503)
		if !r.Close || body != `{"error":"busy"}` {
			t.Fatalf("unexpected rejection %v %q", r, body)
		}
		if _, err := br.ReadByte(); err != io.EOF {
			t.Fatalf("expected EOF after rejection, got %v", err)
		}
	}
	resume()
	for _, c := range active {
		br := bufio.NewReader(c)
		for i := range 2 {
			if i == 1 {
				write(t, c, get)
			}
			if r, body := read(t, br, "GET", 200); r.Close || body != "true" {
				t.Fatalf("unexpected response %v %q", r, body)
			}
		}
	}
	t.Logf("admitted=%d rejected_busy=%d reused=%d", admitted, excess, admitted)
}
