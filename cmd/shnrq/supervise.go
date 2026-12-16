package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/internal/childlog"
	"shanraq.com/observe"
)

type supervisor struct {
	metrics               *observe.ClusterMonitor
	binary, host, release string
	interval, backoff     time.Duration
	maxRestarts           int
	pool                  replicaPool
}

// Publish a new immutable list only on admission or withdrawal. A request
// already dispatched stays with its original replica, even during a drain.
type replicaPool struct {
	mu   sync.Mutex
	live atomic.Pointer[[]*httputil.ReverseProxy]
	next atomic.Uint64
}

func (p *replicaPool) change(proxy *httputil.ReverseProxy, admit bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var members []*httputil.ReverseProxy
	if prev := p.live.Load(); prev != nil {
		members = slices.Clone(*prev)
	}
	if admit {
		members = append(members, proxy)
	} else {
		members = slices.DeleteFunc(members, func(m *httputil.ReverseProxy) bool { return m == proxy })
	}
	p.live.Store(&members)
}

func (p *replicaPool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	members := p.live.Load()
	if members == nil || len(*members) == 0 {
		w.Header().Set("Retry-After", "1")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "No ready replicas", http.StatusServiceUnavailable)
		return
	}
	i := (p.next.Add(1) - 1) % uint64(len(*members))
	(*members)[i].ServeHTTP(w, r)
}

func replicaProxy(addr string, transport http.RoundTripper) *httputil.ReverseProxy {
	return originProxy(&url.URL{Scheme: "http", Host: addr}, transport)
}

func originProxy(target *url.URL, transport http.RoundTripper) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{Transport: transport, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
	}}
}

func runSupervise(ctx context.Context, args []string, out io.Writer) error {
	var s supervisor
	fs := flag.NewFlagSet("supervise", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: shnrq supervise -host HOST -release ID [flags] /absolute/path/to/server")
		fs.PrintDefaults()
	}
	listen := fs.String("listen", "127.0.0.1:8091", "loopback or private mTLS address for this release")
	identity := peerFlags(fs)
	metricsFile := fs.String("cluster-file", "", "absolute path for a private replicas snapshot")
	replicas := fs.Int("replicas", 2, "number of local processes (1 to 32)")
	fs.StringVar(&s.host, "host", "", "required production Host")
	fs.StringVar(&s.release, "release", "", "required release ID on both probes")
	fs.DurationVar(&s.interval, "interval", time.Second, "delay between probe pairs")
	fs.DurationVar(&s.backoff, "backoff", time.Second, "initial restart delay (up to 30s)")
	fs.IntVar(&s.maxRestarts, "max-restarts", 5, "replacement attempts per slot before quarantine")
	if err := fs.Parse(args); err != nil {
		return err
	}
	addr, err := netip.ParseAddrPort(*listen)
	if err != nil || addr.Addr().Zone() != "" || !(addr.Addr().IsLoopback() || addr.Addr().IsPrivate()) {
		return errors.New("-listen requires a numeric loopback or private address and port")
	}
	tc, err := identity.config(true)
	if err != nil {
		return err
	}
	if !addr.Addr().IsLoopback() && tc == nil {
		return errors.New("private listeners require -cert, -key and -ca")
	}
	if !config.ValidAuthority(s.host) || !validRelease(s.release) {
		return errors.New("supervise requires a valid -host and -release")
	}
	if *replicas < 1 || *replicas > 32 || s.interval <= 0 || s.backoff <= 0 || s.backoff > 30*time.Second || s.maxRestarts < 0 {
		return errors.New("invalid replica count, probe interval or restart policy")
	}
	s.binary = fs.Arg(0)
	if fs.NArg() != 1 || !filepath.IsAbs(s.binary) {
		return errors.New("supervise requires one absolute path to a trusted application binary")
	}
	if info, err := os.Stat(s.binary); err != nil || !info.Mode().IsRegular() {
		return errors.New("application binary must be a regular file")
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr.String())
	if err != nil {
		return err
	}
	scheme := "http"
	if tc != nil {
		scheme = "https"
	}
	if *metricsFile != "" {
		s.metrics = observe.NewClusterMonitor("replicas", *replicas)
		stopExport, exportErr := observe.StartClusterExport(*metricsFile, s.metrics.Snapshot)
		if exportErr != nil {
			ln.Close()
			return exportErr
		}
		defer stopExport()
	}
	if _, err := fmt.Fprintln(out, scheme+"://"+ln.Addr().String()); err != nil {
		ln.Close()
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("release", s.release)
	front, stop := context.WithCancel(ctx)
	defer stop()
	// Keep existing children alive until the front end finishes draining.
	workers, terminate := context.WithCancel(context.WithoutCancel(ctx))
	defer terminate()
	var wg sync.WaitGroup
	for i := 1; i <= *replicas; i++ {
		wg.Go(func() { s.watchSlot(front, workers, logger.With("slot", i), i-1) })
	}
	go func() { wg.Wait(); stop() }()
	server := shanraq.NewServer(&s.pool)
	if tc != nil {
		server.TLSConfig = tc
		err = shanraq.ServeTLS(front, ln, server, "", "", 10*time.Second)
	} else {
		err = shanraq.Serve(front, ln, server, 10*time.Second)
	}
	stop()
	terminate()
	wg.Wait()
	if err == nil && ctx.Err() == nil {
		return errors.New("all replica slots quarantined")
	}
	return err
}

func (s *supervisor) watchSlot(front, workers context.Context, log *slog.Logger, index int) {
	attempts, delay := 0, s.backoff
	for front.Err() == nil {
		stable, err := s.runChild(workers, log, index)
		if front.Err() != nil {
			return
		}
		if stable {
			attempts, delay = 0, s.backoff
		}
		if attempts >= s.maxRestarts {
			if s.metrics != nil {
				s.metrics.Record(index, "quarantined", -1)
			}
			log.Error("replica quarantined", "restarts", attempts, "error", err)
			return
		}
		attempts++
		if s.metrics != nil {
			s.metrics.Record(index, "restarting", -1)
		}
		log.Warn("replica restarting", "attempt", attempts, "delay", delay.String(), "error", err)
		select {
		case <-front.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (s *supervisor) runChild(ctx context.Context, log *slog.Logger, index int) (bool, error) {
	cmd := exec.Command(s.binary)
	cmd.Env = append(os.Environ(), "APP_ENV=production", "HTTP_ADDR=127.0.0.1:0", "HTTP_ALLOWED_HOSTS="+s.host,
		"HTTP_DRAIN_DELAY=0s", "HTTP_SHUTDOWN_TIMEOUT=10s")
	address := make(chan string, 1)
	cmd.Stdout = childlog.Listening(os.Stderr, true, address)
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return false, err
	}
	log = log.With("pid", cmd.Process.Pid)
	child, exited := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
		exited()
	}()
	defer func() {
		select {
		case <-done:
			return
		default:
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err == nil {
			select {
			case <-done:
				return
			case <-time.After(11 * time.Second):
			}
		}
		_ = cmd.Process.Kill()
		<-done
	}()
	select {
	case <-child.Done():
		return false, errors.New("process stopped before listening")
	case <-time.After(10 * time.Second):
		return false, errors.New("startup timed out")
	case addr := <-address:
		return s.monitor(child, addr, log, index)
	}
}

func (s *supervisor) monitor(ctx context.Context, addr string, log *slog.Logger, index int) (bool, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := probeClient()
	client.Transport = transport
	proxy := replicaProxy(addr, transport)
	admitted, stable := false, false
	defer func() {
		if admitted {
			s.pool.change(proxy, false)
		}
	}()
	var healthySince time.Time
	var lastFailure string
	successes, failures := 0, 0
	for ctx.Err() == nil {
		started := time.Now()
		_, failure := checkProbe(ctx, client, "http://"+addr, "/healthz", s.host, s.release)
		if failure != "" {
			failures++
		} else {
			failures = 0
			_, failure = checkProbe(ctx, client, "http://"+addr, "/readyz", s.host, s.release)
		}
		if ctx.Err() != nil {
			break
		}
		if failure != "" {
			successes = 0
			if admitted {
				s.pool.change(proxy, false)
				admitted = false
				log.Warn("replica withdrawn", "reason", failure)
			} else if failure != lastFailure {
				log.Warn("replica unavailable", "reason", failure)
			}
			lastFailure = failure
		} else {
			lastFailure = ""
			if successes == 0 {
				healthySince = time.Now()
			}
			successes++
			if successes == 2 {
				s.pool.change(proxy, true)
				admitted = true
				log.Info("replica ready", "addr", addr)
			}
			if admitted && time.Since(healthySince) >= time.Minute {
				stable = true
			}
		}
		recordProbe(s.metrics, index, started, admitted, failure)
		if failures >= 3 {
			return stable, errors.New(failure)
		}
		select {
		case <-ctx.Done():
		case <-time.After(s.interval):
		}
	}
	return stable, errors.New("process stopped")
}
