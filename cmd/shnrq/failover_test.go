package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/observe"
)

func TestFailoverDialOnly(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("unreachable")}
	for _, tc := range []struct {
		method, body string
		failure      error
		fallback     bool
	}{
		{"GET", "", dial, true},
		{"HEAD", "", dial, true},
		{"POST", "", dial, false},
		{"PUT", "data", dial, false},
		{"GET", "data", dial, false},
		{"GET", "", io.EOF, false},
		{"GET", "", &net.OpError{Op: "read", Err: io.ErrUnexpectedEOF}, false},
		{"GET", "", nil, false},
	} {
		var p replicaPool
		a, _ := url.Parse("https://a.test")
		b, _ := url.Parse("https://b.test")
		calls := 0
		first := &nodeTransport{node: a, pool: &p, base: probeTransport(func(r *http.Request) (*http.Response, error) {
			if tc.failure == nil {
				return &http.Response{StatusCode: 503}, nil
			}
			return nil, tc.failure
		})}
		second := &nodeTransport{node: b, pool: &p, base: probeTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != "https://b.test/path?q=1" || r.Host != "app.test" {
				t.Fatal(r.URL, r.Host)
			}
			return nil, dial
		})}
		p.change(originProxy(a, first), true)
		p.change(originProxy(b, second), true)
		req := httptest.NewRequest(tc.method, "https://a.test/path?q=1", nil)
		req.Host = "app.test"
		if tc.body != "" {
			req.Body = io.NopCloser(strings.NewReader(tc.body))
		}
		resp, err := first.RoundTrip(req)
		if (tc.failure == nil && (err != nil || resp.StatusCode != 503)) || (tc.failure != nil && err != tc.failure) ||
			(calls == 1) != tc.fallback || calls > 1 || req.URL.Host != "a.test" {
			t.Fatal(tc.method, tc.failure, calls, err)
		}
	}
}

func TestFailoverOrigins(t *testing.T) {
	for _, tc := range []struct {
		secure  bool
		origins []string
	}{
		{false, []string{"http://127.0.0.1"}},
		{false, []string{"http://127.0.0.1", "http://10.0.0.2"}},
		{false, []string{"http://127.0.0.1", "http://localhost"}},
		{false, []string{"http://127.0.0.1", "https://b.test"}},
		{false, []string{"http://127.0.0.1", "http://[::ffff:127.0.0.1]:080"}},
		{true, []string{"https://A.test.", "https://a.test:443/"}},
		{true, []string{"https://a.test", "http://127.0.0.1"}},
		{true, []string{"https://a.test", "https://secret@b.test"}},
		{true, []string{"https://a.test", "https://b.test/other"}},
		{true, []string{"https://a.test", "https://b.test?token=secret"}},
	} {
		if _, err := nodeOrigins(tc.origins, tc.secure); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(tc, err)
		}
	}
	if nodes, err := nodeOrigins([]string{"https://a.test", "https://[fd00::2]:8443"}, true); err != nil || nodes[0].Host != "a.test:443" {
		t.Fatal(nodes, err)
	}
	if err := runSupervise(t.Context(), []string{"-listen", "10.0.0.1:9090"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-ca") {
		t.Fatal(err)
	}
	if err := runFailover(t.Context(), []string{"-listen", "0.0.0.0:8080"}, io.Discard); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatal(err)
	}
	if _, err := (peerIdentity{cert: "only"}).config(true); err == nil {
		t.Fatal("partial TLS identity accepted")
	}
}

// Separate ephemeral trust anchors let the test verify both directions of mTLS.
func testIdentity(t *testing.T, usage x509.ExtKeyUsage) peerIdentity {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(int64(usage)), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{usage}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	save := func(kind string, data []byte) string {
		path := filepath.Join(dir, kind+".pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return peerIdentity{cert: save("CERTIFICATE", der), key: save("PRIVATE KEY", priv)}
}

func TestFailoverMutualTLS(t *testing.T) {
	client, server := testIdentity(t, x509.ExtKeyUsageClientAuth), testIdentity(t, x509.ExtKeyUsageServerAuth)
	client.ca, server.ca = server.cert, client.cert
	tc, err := client.config(false)
	if err != nil {
		t.Fatal(err)
	}
	st, err := server.config(true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	g := gateway{host: "shop.test", release: "v1", interval: 10 * time.Millisecond, tls: tc, log: slog.New(slog.DiscardHandler)}
	g.metrics = observe.NewClusterMonitor("gateway", 2)
	var wrong, drain atomic.Bool
	wrong.Store(true)
	var checks atomic.Int32
	for index, name := range []string{"a", "b"} {
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != g.host || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
				t.Error("missing client identity or incorrect Host")
			}
			w.Header().Set("X-Shanraq-Release", "v1")
			if r.URL.Path == "/readyz" && name == "b" {
				if wrong.Load() {
					w.Header().Set("X-Shanraq-Release", "v2")
				}
				checks.Add(1)
			}
			if r.URL.Path == "/readyz" && name == "a" && drain.Load() {
				w.WriteHeader(503)
				return
			}
			if r.URL.Path == "/" {
				io.WriteString(w, name)
				return
			}
			observe.Health(w, r)
		}))
		s.TLS = st.Clone()
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		s.StartTLS()
		t.Cleanup(s.Close)
		for _, unauthorized := range []*tls.Config{{RootCAs: tc.RootCAs}, {RootCAs: st.ClientCAs, Certificates: tc.Certificates}} {
			c := &http.Client{Transport: &http.Transport{TLSClientConfig: unauthorized}, Timeout: time.Second}
			if resp, err := c.Get(s.URL); err == nil {
				resp.Body.Close()
				t.Fatal("unverified peer connected")
			}
		}
		node, _ := url.Parse(s.URL)
		wg.Go(func() { g.watch(ctx, node, index) })
	}
	defer func() { cancel(); wg.Wait() }()
	wait := func(count int) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			l := g.pool.live.Load()
			nodes := g.metrics.Snapshot().Nodes
			if checks.Load() >= 3 && l != nil && len(*l) == count &&
				(nodes[0].State == "ready") == !drain.Load() && (nodes[1].State == "ready") == !wrong.Load() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("expected %d available nodes, got %v", count, g.pool.live.Load())
	}
	call := func(host, path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+path, nil))
		if w.Code != code {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if path != "/" && w.Header().Get("X-Shanraq-Release") != "v1" {
			t.Fatal("gateway probe missing release")
		}
		return w.Body.String()
	}
	wait(1)
	call("wrong.test", "/", 421)
	if call(g.host, "/", 200) != "a" {
		t.Fatal("unexpected release")
	}
	wrong.Store(false)
	wait(2)
	if call(g.host, "/", 200) == call(g.host, "/", 200) {
		t.Fatal("traffic did not rotate")
	}
	drain.Store(true)
	wait(1)
	if call(g.host, "/", 200) != "b" {
		t.Fatal("draining node received traffic")
	}
	wrong.Store(true)
	wait(0)
	call(g.host, "/healthz", 200)
	call(g.host, "/readyz", 503)
	call(g.host, "/", 503)
	drain.Store(false)
	wait(1)
	call(g.host, "/readyz", 200)
	if call(g.host, "/", 200) != "a" {
		t.Fatal("recovered node not readmitted")
	}
}
