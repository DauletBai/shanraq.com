package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/observe"
)

type peerIdentity struct{ cert, key, ca string }

func peerFlags(fs *flag.FlagSet) *peerIdentity {
	p := new(peerIdentity)
	fs.StringVar(&p.cert, "cert", "", "local certificate chain for mutual TLS (PEM)")
	fs.StringVar(&p.key, "key", "", "matching private key (PEM)")
	fs.StringVar(&p.ca, "ca", "", "dedicated CA certificates for the other side (PEM)")
	return p
}

func (p peerIdentity) config(server bool) (*tls.Config, error) {
	if p == (peerIdentity{}) {
		return nil, nil
	}
	if p.cert == "" || p.key == "" || p.ca == "" {
		return nil, errors.New("mutual TLS requires -cert, -key and -ca together")
	}
	pair, err := tls.LoadX509KeyPair(p.cert, p.key)
	if err != nil {
		return nil, fmt.Errorf("load peer identity: %w", err)
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(p.ca)
	if err != nil {
		return nil, err
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("no certificates in -ca")
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}
	if server {
		tc.ClientAuth = tls.RequireAndVerifyClientCert
		tc.ClientCAs = roots
	} else {
		tc.RootCAs = roots
	}
	return tc, nil
}

func nodeOrigins(raw []string, secure bool) ([]*url.URL, error) {
	if len(raw) < 2 || len(raw) > 32 {
		return nil, errors.New("failover requires 2 to 32 distinct node origins")
	}
	seen := make(map[string]bool)
	var nodes []*url.URL
	for _, arg := range raw {
		origin := probeOrigin(arg)
		if origin == "" {
			return nil, errors.New("expected a node origin without credentials, path, query or fragment")
		}
		u, _ := url.Parse(origin)
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		ip, err := netip.ParseAddr(host)
		if err == nil {
			host = ip.Unmap().String()
		}
		port := u.Port()
		if secure {
			if u.Scheme != "https" {
				return nil, errors.New("mutual TLS requires HTTPS for every node")
			}
			if port == "" {
				port = "443"
			}
		} else {
			if u.Scheme != "http" || !ip.IsLoopback() {
				return nil, errors.New("use -cert, -key and -ca for HTTPS nodes, or HTTP on numeric loopback for local testing")
			}
			if port == "" {
				port = "80"
			}
		}
		number, err := strconv.Atoi(port)
		if err != nil {
			return nil, errors.New("invalid node port")
		}
		key := net.JoinHostPort(host, strconv.Itoa(number))
		if seen[key] {
			return nil, errors.New("duplicate failover node")
		}
		seen[key] = true
		u.Host = key
		nodes = append(nodes, u)
	}
	return nodes, nil
}

type gateway struct {
	metrics       *observe.ClusterMonitor
	pool          replicaPool
	host, release string
	interval      time.Duration
	tls           *tls.Config
	log           *slog.Logger
}

// Keep one fallback for reads that could not even open a connection.
// Never infer whether a server committed a write from a timeout or a 5xx.
type nodeTransport struct {
	base http.RoundTripper
	node *url.URL
	pool *replicaPool
}

func (t *nodeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err == nil || r.Context().Err() != nil || (r.Method != "GET" && r.Method != "HEAD") ||
		(r.Body != nil && r.Body != http.NoBody) || r.Header.Get("Upgrade") != "" {
		return resp, err
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return resp, err
	}
	live := t.pool.live.Load()
	if live != nil {
		for _, proxy := range *live {
			other, ok := proxy.Transport.(*nodeTransport)
			if ok && other.node.Host != t.node.Host {
				next := r.Clone(r.Context())
				next.URL.Scheme, next.URL.Host = other.node.Scheme, other.node.Host
				return other.base.RoundTrip(next)
			}
		}
	}
	return resp, err
}

func runFailover(ctx context.Context, args []string, out io.Writer) error {
	var g gateway
	fs := flag.NewFlagSet("failover", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: shnrq failover -host HOST -release ID [flags] ORIGIN ORIGIN ...")
		fs.PrintDefaults()
	}
	listen := fs.String("listen", "127.0.0.1:8090", "loopback address behind the ingress proxy")
	fs.StringVar(&g.host, "host", "", "required application Host")
	fs.StringVar(&g.release, "release", "", "required release ID on every node")
	fs.DurationVar(&g.interval, "interval", time.Second, "delay between node checks")
	identity := peerFlags(fs)
	metricsFile := fs.String("cluster-file", "", "absolute path for a private gateway snapshot")
	if err := fs.Parse(args); err != nil {
		return err
	}
	addr, err := netip.ParseAddrPort(*listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return errors.New("-listen requires a numeric loopback address and port")
	}
	if !config.ValidAuthority(g.host) || !validRelease(g.release) || g.interval <= 0 {
		return errors.New("failover requires a valid -host, -release and positive -interval")
	}
	g.tls, err = identity.config(false)
	if err != nil {
		return err
	}
	nodes, err := nodeOrigins(fs.Args(), g.tls != nil)
	if err != nil {
		return err
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", addr.String())
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if node.Scheme == "http" && node.Host == ln.Addr().String() {
			ln.Close()
			return errors.New("a gateway cannot target its own listener")
		}
	}
	if *metricsFile != "" {
		g.metrics = observe.NewClusterMonitor("gateway", len(nodes))
		stopExport, exportErr := observe.StartClusterExport(*metricsFile, g.metrics.Snapshot)
		if exportErr != nil {
			ln.Close()
			return exportErr
		}
		defer stopExport()
	}
	if _, err := fmt.Fprintln(out, "http://"+ln.Addr().String()); err != nil {
		ln.Close()
		return err
	}
	g.log = slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("release", g.release)
	lifetime, stop := context.WithCancel(ctx)
	defer stop()
	var wg sync.WaitGroup
	for index, node := range nodes {
		wg.Go(func() { g.watch(lifetime, node, index) })
	}
	err = shanraq.Serve(lifetime, ln, shanraq.NewServer(&g), 10*time.Second)
	stop()
	wg.Wait()
	return err
}

// Liveness belongs to the gateway. Readiness reflects this gateway's view
// of the release, including during a network partition.
func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(g.host, r.Host) {
		http.Error(w, "Invalid host", http.StatusMisdirectedRequest)
		return
	}
	if (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/healthz" || r.URL.Path == "/readyz") {
		w.Header().Set("X-Shanraq-Release", g.release)
		live := g.pool.live.Load()
		if r.URL.Path == "/readyz" && (live == nil || len(*live) == 0) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"status":"unavailable"}`)
			return
		}
		observe.Health(w, r)
		return
	}
	g.pool.ServeHTTP(w, r)
}

// A slow node cannot delay checks on another host. Use the same endpoint,
// trust roots and HTTP Host for probes and application traffic.
func (g *gateway) watch(ctx context.Context, node *url.URL, index int) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = g.tls
	transport.DialContext = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 2 * time.Second
	transport.ResponseHeaderTimeout = 25 * time.Second
	defer transport.CloseIdleConnections()
	client := probeClient()
	client.Transport = transport
	proxy := originProxy(node, &nodeTransport{base: transport, node: node, pool: &g.pool})
	origin := node.String()
	log := g.log.With("node", origin)
	admitted := false
	defer func() {
		if admitted {
			g.pool.change(proxy, false)
		}
	}()
	successes := 0
	lastFailure := ""
	for ctx.Err() == nil {
		started := time.Now()
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, _, failure := probePair(check, client, origin, g.host, g.release)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if failure != "" {
			successes = 0
			if admitted {
				g.pool.change(proxy, false)
				admitted = false
				transport.CloseIdleConnections()
			}
			if lastFailure != failure {
				log.Warn("node unavailable", "reason", failure)
			}
		} else if !admitted {
			successes++
			if successes == 2 {
				g.pool.change(proxy, true)
				admitted = true
				log.Info("node ready")
			}
		}
		recordProbe(g.metrics, index, started, admitted, failure)
		lastFailure = failure
		select {
		case <-ctx.Done():
			return
		case <-time.After(g.interval):
		}
	}
}

func recordProbe(metrics *observe.ClusterMonitor, index int, start time.Time, admitted bool, failure string) {
	if metrics == nil {
		return
	}
	state := "checking"
	if failure != "" {
		state = "unavailable"
	} else if admitted {
		state = "ready"
	}
	metrics.Record(index, state, time.Since(start))
}
