package shanraq

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/readhttp"
)

// BenchmarkTransitionTCP times a request, not dial or shutdown. The second
// and subsequent requests are byte-identical on all three paths. Only the
// warm-up User-Agent differs on the continuously native connection.
// One iteration visits all three paths in rotating order on fresh sockets.
func BenchmarkTransitionTCP(b *testing.B) {
	transitionTCP(b, nil)
}

type testListener interface {
	Serve(net.Listener) error
	Close() error
}

type experimentFactory func() (testListener, error)

func transitionTCP(b *testing.B, experiment experimentFactory) {
	cfg := config.HTTP{Addr: "127.0.0.1:0", PublicNativeHTTP: true, AllowedHosts: []string{"example.test"}}
	newEndpoint := func(native bool, factory experimentFactory) (string, *atomic.Int64) {
		m := new(Mux)
		GetBoundedJSON(m, "/items/{id}", func(_ context.Context, id string) (string, error) { return id, nil })
		seen := new(atomic.Int64)
		h := planRoutes(m).handler
		if !native {
			h = Handler(cfg, m)
		}
		std := NewServer(h)
		std.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				seen.Add(1)
			}
		}
		var engine testListener = std
		if factory != nil {
			var err error
			engine, err = factory()
			if err != nil {
				b.Fatal(err)
			}
		} else if native {
			s, err := readhttp.NewPublic(std, cfg, nil)
			if err != nil {
				b.Fatal(err)
			}
			engine = s
		}
		ln, err := net.Listen("tcp4", cfg.Addr)
		if err != nil {
			b.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- engine.Serve(ln) }()
		b.Cleanup(func() {
			engine.Close()
			if err := <-done; !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				b.Error(err)
			}
		})
		return ln.Addr().String(), seen
	}
	native, transfers := newEndpoint(true, nil)
	standard, accepts := newEndpoint(false, nil)
	const head = "GET /items/42 HTTP/1.1\r\nHost: example.test\r\nUser-Agent: "
	const warm = head + "a\r\n\r\n"
	const measured = head + "b\r\n\r\n"
	type path struct {
		name, addr, start   string
		count               *atomic.Int64
		wantWarm, wantAfter int64
		second, later       []time.Duration
	}
	paths := []path{
		{name: "native", addr: native, start: measured, count: transfers},
		{name: "transfer", addr: native, start: warm, count: transfers, wantAfter: 1},
		{name: "standard", addr: standard, start: warm, count: accepts, wantWarm: 1, wantAfter: 1},
	}
	if experiment != nil {
		addr, count := newEndpoint(true, experiment)
		paths = append(paths, path{name: "jethttp", addr: addr, start: warm, count: count})
	}
	const follow = 4
	for i := range paths {
		paths[i].second = make([]time.Duration, 0, b.N)
		paths[i].later = make([]time.Duration, 0, follow*b.N)
	}
	run := func(p *path) {
		before := p.count.Load()
		c, err := net.DialTimeout("tcp4", p.addr, 5*time.Second)
		if err != nil {
			b.Fatal(err)
		}
		defer c.Close()
		// Reclaim the ephemeral port after the last *complete* reply. Close
		// is outside all request samples. No system TCP tuning is needed.
		if err := c.(*net.TCPConn).SetLinger(0); err != nil {
			b.Fatal(err)
		}
		if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			b.Fatal(err)
		}
		br := bufio.NewReader(c)
		var last string
		for n := 0; n < 2+follow; n++ {
			wire, want := measured, p.wantAfter
			if n == 0 {
				wire, want = p.start, p.wantWarm
			}
			start := time.Now()
			if _, err := io.WriteString(c, wire); err != nil {
				b.Fatal(err)
			}
			resp, err := http.ReadResponse(br, nil)
			if err != nil {
				b.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			elapsed := time.Since(start)
			id := resp.Header.Get("X-Request-ID")
			if err != nil || resp.StatusCode != 200 || string(body) != `"42"` || resp.Close || id == "" || id == last || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
				b.Fatalf("%s response %d: %v %q %v", p.name, n, resp.Status, body, err)
			}
			last = id
			if got := p.count.Load() - before; got != want {
				b.Fatalf("%s request %d: net/http accepted %d, want %d", p.name, n+1, got, want)
			}
			if n == 1 {
				p.second = append(p.second, elapsed)
			}
			if n > 1 {
				p.later = append(p.later, elapsed)
			}
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range paths {
			run(&paths[(i+j)%len(paths)])
		}
	}
	b.StopTimer()
	for _, p := range paths {
		for phase, values := range map[string][]time.Duration{"second": p.second, "later": p.later} {
			slices.Sort(values)
			b.ReportMetric(float64(values[(len(values)-1)/2])/1e3, p.name+"-"+phase+"-p50-us")
			b.ReportMetric(float64(values[(99*len(values)-1)/100])/1e3, p.name+"-"+phase+"-p99-us")
		}
	}
}
