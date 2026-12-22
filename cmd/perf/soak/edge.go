package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	shnrq "shanraq.com"
	settings "shanraq.com/config"
	"shanraq.com/internal/proxy"
	"shanraq.com/readhttp"
)

const testName = "shanraq-soak.test"

type edgeOptions struct {
	streams               int
	streamStats, profiled bool
	backend               string
	pooled, noReuse       bool
}

type edgeInfo struct {
	Handoffs                                uint64 `json:",omitempty"`
	MaxStreams                              int    `json:",omitempty"`
	StreamStats                             bool   `json:",omitempty"`
	Profiled                                bool   `json:",omitempty"`
	Upstream                                string `json:",omitempty"`
	Pooled                                  bool
	Backend, Platform, Go, Revision, Kernel string
}

type reading struct {
	Edge  edgeInfo
	Stats snapshot
}

func private(ip netip.Addr) bool {
	return ip.Is4() && (ip.IsPrivate() || ip.IsLoopback())
}

func endpoint(addr string) error {
	a, err := netip.ParseAddrPort(addr)
	if err != nil || !private(a.Addr()) || a.Port() == 0 {
		return errors.New("expected a private or loopback IPv4 address with a nonzero port")
	}
	return nil
}

// Discard unrelated peers before any TLS or HTTP processing.
type peerListener struct {
	net.Listener
	peer netip.Addr
}

func (l peerListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap() == l.peer {
			return c, nil
		}
		c.Close()
	}
}

func edgeCommand(args []string) error {
	f := flag.NewFlagSet("edge", flag.ContinueOnError)
	addr := f.String("listen", "", "private IPv4:port for the TLS listener")
	peer := f.String("peer", "", "only accept this generator IPv4 address")
	cert := f.String("cert", "", "benchmark TLS certificate")
	key := f.String("key", "", "benchmark TLS private key")
	backend := f.String("backend", "read", "direct TLS handler or loopback proxy backend (direct, read, standard, typed-read or typed-standard)")
	noReuse := f.Bool("no-reuse", false, "open a new upstream connection per request for a control run")
	unpooled := f.Bool("unpooled", false, "disable reuse of proxy copy buffers for a control run")
	streams := f.Int("max-streams", 256, "HTTP/2 concurrent stream limit per connection (1–256)")
	stats := f.Bool("stream-stats", false, "group handler durations by same-connection overlap at entry")
	profiles := f.String("profile-dir", "", "new private directory for local CPU, mutex and block profiles")
	ttl := f.Duration("ttl", 10*time.Minute, "maximum lifetime (up to 2 hours)")
	if err := f.Parse(args); err != nil {
		return err
	}
	// Only local smoke tests request a port from the OS.
	if err := endpoint(*addr); err != nil && *addr != "127.0.0.1:0" {
		return err
	}
	ip, err := netip.ParseAddr(*peer)
	if err != nil || !private(ip) || f.NArg() != 0 || *ttl <= 0 || *ttl > 2*time.Hour || !validBackend(*backend) {
		return errors.New("edge requires a private or loopback -peer, a supported backend and a positive -ttl up to 2h")
	}
	if typedBackend(*backend) && *noReuse {
		return errors.New("typed JSON comparison requires upstream keep-alive")
	}
	if *backend == "direct" && (*unpooled || *noReuse) {
		return errors.New("direct TLS has no upstream, remove -unpooled and -no-reuse")
	}
	if *streams < 1 || *streams > 256 {
		return errors.New("-max-streams must be between 1 and 256")
	}
	pair, err := tls.LoadX509KeyPair(*cert, *key)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *ttl)
	defer cancel()
	ln, err := net.Listen("tcp4", *addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	opts := edgeOptions{backend: *backend, pooled: *backend != "direct" && !*unpooled, noReuse: *noReuse,
		streams: *streams, streamStats: *stats, profiled: *profiles != ""}
	run := func() error { return serveEdge(ctx, peerListener{ln, ip}, pair, opts) }
	if opts.profiled {
		return profileEdge(*profiles, run)
	}
	return run()
}

func validBackend(name string) bool {
	return name == "standard" || name == "read" || name == "direct" || typedBackend(name)
}

func typedBackend(name string) bool {
	return name == "typed-standard" || name == "typed-read"
}

func (e edgeInfo) checkTyped(cfg config) error {
	if !typedBackend(e.Backend) {
		return nil
	}
	if !cfg.JSON || cfg.Protocol == "" || e.Upstream != "keep-alive" {
		return errors.New("typed backends require -json over TLS and upstream keep-alive")
	}
	if e.Handoffs != 0 {
		return fmt.Errorf("typed benchmark switched to net/http on %d connections", e.Handoffs)
	}
	return nil
}

// Direct and proxied requests use the same application and TLS listener.
// The experimental Read server always stays on loopback.
func serveEdge(ctx context.Context, ln net.Listener, pair tls.Certificate, opts edgeOptions) error {
	cfg := settings.HTTP{Production: true, AllowedHosts: []string{"test"}}
	var routes http.Handler
	var mux shnrq.Mux
	if typedBackend(opts.backend) {
		shnrq.GetBoundedJSON(&mux, "/items/{id}", func(_ context.Context, id string) (item, error) {
			return item{id, id == "42"}, nil
		})
		routes = &mux
	} else {
		routes = workload(true)
	}
	h := shnrq.Handler(cfg, routes)
	var dials, handoffs atomic.Uint64
	if opts.backend == "direct" {
		return serveFrontend(ctx, ln, pair, opts, h, &dials, &handoffs)
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer local.Close()

	var app interface {
		Serve(net.Listener) error
		Close() error
	} = &readhttp.Server{Handler: h}
	switch opts.backend {
	case "typed-standard", "typed-read":
		standard := shnrq.NewServer(h)
		app = standard
		if opts.backend == "typed-read" {
			// Only connections handed to the fallback reach ConnState.
			standard.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					handoffs.Add(1)
				}
			}
			app = readhttp.NewMixed(standard, &mux.ServeMux)
		}
	case "standard":
		app = &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second}
	}
	defer app.Close()

	var dialer net.Dialer
	transport := &http.Transport{
		DisableKeepAlives: opts.noReuse,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				dials.Add(1)
			}
			return conn, err
		},
		DisableCompression: true, MaxIdleConnsPerHost: 256, MaxConnsPerHost: 256,
		IdleConnTimeout: 12 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
	}
	defer transport.CloseIdleConnections()
	target := &url.URL{Scheme: "http", Host: local.Addr().String()}
	rp := &httputil.ReverseProxy{Transport: transport, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.Out.Host = p.In.Host
		// The two synthetic JSON backends use the same minimal headers.
		// Forwarding metadata would force the native path to hand off.
		if !typedBackend(opts.backend) {
			p.SetXForwarded()
		}
	}}
	if opts.pooled {
		rp.BufferPool = make(proxy.Buffers, 64)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := app.Serve(local)
		done <- err
		cancel()
	}()
	err = serveFrontend(ctx, ln, pair, opts, rp, &dials, &handoffs)
	select {
	case appErr := <-done:
		return appErr
	default:
		return err
	}
}

func serveFrontend(ctx context.Context, ln net.Listener, pair tls.Certificate, opts edgeOptions, handler http.Handler, dials, handoffs *atomic.Uint64) error {
	upstream := ""
	if opts.backend != "direct" {
		upstream = "keep-alive"
	}
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	info := edgeInfo{
		MaxStreams: opts.streams, StreamStats: opts.streamStats, Profiled: opts.profiled,
		Upstream: upstream, Pooled: opts.pooled, Backend: opts.backend, Platform: runtime.GOOS + "/" + runtime.GOARCH,
		Go: runtime.Version(), Revision: revision(), Kernel: strings.TrimSpace(string(kernel)),
	}
	if info.MaxStreams == 0 {
		info.MaxStreams = 256
	}
	if opts.noReuse {
		info.Upstream = "close"
	}
	sample := sampler()
	var mu sync.Mutex
	var probe concurrencyProbe
	if opts.streamStats {
		probe.timings = new(handlerTimings)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_soak/sample", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		v := sample()
		if probe.timings != nil {
			v.Handlers = probe.timings.take()
			v.ServerCPU = processCPU()
		}
		v.PeakPerConn = probe.peak.Swap(0)
		mu.Unlock()
		// Independent clocks cannot establish per-request GC overlap.
		v.Ends = nil
		v.TCP = readTCP()
		v.UpstreamDials = dials.Load()
		w.Header().Set("Content-Type", "application/json")
		sampleInfo := info
		sampleInfo.Handoffs = handoffs.Load()
		json.NewEncoder(w).Encode(reading{sampleInfo, v})
	})
	mux.Handle("GET /", probe.wrap(handler))
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	srv := shnrq.NewServer(mux)
	srv.ConnContext = probe.connection
	srv.Protocols = protocols
	srv.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: info.MaxStreams}
	srv.ReadTimeout = 0
	srv.WriteTimeout = 10 * time.Second
	srv.IdleTimeout = 15 * time.Second
	srv.MaxHeaderBytes = 16 << 10
	srv.TLSConfig = &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
	}
	fmt.Printf("Benchmark edge ready at %s (%s)\n", ln.Addr(), opts.backend)
	return shnrq.ServeTLS(ctx, ln, srv, "", "", 3*time.Second)
}

func clientTLS(pem []byte) (*tls.Config, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid benchmark certificate")
	}
	return &tls.Config{RootCAs: roots, ServerName: testName, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}, nil
}

func (cfg config) network(ctx context.Context, addr, cert string, resume bool, r *report) error {
	if err := endpoint(addr); err != nil {
		return err
	}
	pem, err := os.ReadFile(cert)
	if err != nil {
		return err
	}
	tc, err := clientTLS(pem)
	if err != nil {
		return err
	}
	// Never share tickets between runs or with the sampling connection.
	control := tc.Clone()
	tc.NextProtos = []string{cfg.alpn()}
	if resume {
		tc.ClientSessionCache = tls.NewLRUClientSessionCache(1)
	}
	var full, resumed []time.Duration
	// Preflights run sequentially. Preserve the first cold connection
	// separately from subsequent data sockets and the control channel.
	dial := func(ctx context.Context) (net.Conn, error) {
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		start := time.Now()
		var d net.Dialer
		conn, err := d.DialContext(deadline, "tcp4", addr)
		if err != nil {
			return nil, err
		}
		connected := time.Now()
		c := tls.Client(conn, tc)
		if err := c.HandshakeContext(deadline); err != nil {
			conn.Close()
			return nil, err
		}
		elapsed := time.Since(connected)
		if c.ConnectionState().NegotiatedProtocol != cfg.alpn() {
			c.Close()
			return nil, fmt.Errorf("expected ALPN %s, got %q", cfg.alpn(), c.ConnectionState().NegotiatedProtocol)
		}
		if r.ConnectUS == 0 {
			r.TCPUS = micros(connected.Sub(start))
			r.TLSUS = micros(elapsed)
		} else if c.ConnectionState().DidResume {
			resumed = append(resumed, elapsed)
		} else {
			full = append(full, elapsed)
		}
		return c, nil
	}
	// Use a separate connection for observations. The first HTTP request
	// on the edge is still the first preflight on the measured path.
	tr := &http.Transport{TLSClientConfig: control, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10}
	defer tr.CloseIdleConnections()
	sample := func() (snapshot, error) {
		deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(deadline, "GET", "https://"+addr+"/_soak/sample", nil)
		if err != nil {
			return snapshot{}, err
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			return snapshot{}, err
		}
		defer res.Body.Close()
		var v reading
		raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
		if err != nil || res.StatusCode != 200 || len(raw) > 65536 || json.Unmarshal(raw, &v) != nil || v.Stats.Procs < 1 || !validBackend(v.Edge.Backend) {
			return snapshot{}, errors.New("invalid benchmark edge sample")
		}
		if err := v.Edge.checkTyped(cfg); err != nil {
			return snapshot{}, err
		}
		if r.Edge != nil && (*r.Edge != v.Edge || v.Stats.Procs != r.ServerProcs) {
			return snapshot{}, errors.New("edge changed during measurement")
		}
		r.Edge = &v.Edge
		v.Stats.Remote = true
		return v.Stats, nil
	}
	if err := cfg.runLoad(ctx, cfg.opener(addr, dial), sample, r); err != nil {
		return err
	}
	r.Handshakes = &handshakes{Cache: resume, Full: len(full), Resumed: len(resumed), FullUS: quantiles(full), ResumedUS: quantiles(resumed)}
	return nil
}
