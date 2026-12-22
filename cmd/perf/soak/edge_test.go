package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPrivateEndpoints(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:1234", "example.com:443", "192.0.2.1:443", "127.0.0.1:0", "[::1]:443", "10.0.0.1"} {
		if endpoint(addr) == nil {
			t.Fatal(addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8443", "10.1.2.3:9443", "192.168.0.1:443", "172.16.0.1:1234"} {
		if err := endpoint(addr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := clientTLS([]byte("not PEM")); err == nil {
		t.Fatal("invalid certificate")
	}
}

func TestTCP(t *testing.T) {
	a := parseTCP("Ip: OutSegs\nTcp: MaxConn RetransSegs OutSegs InSegs\nTcp: -1 5 100 10\n")
	if a == nil || *a != (tcpStats{100, 5}) {
		t.Fatal(a)
	}
	b := tcpStats{150, 6}
	if d := delta(a, &b); d == nil || *d != (tcpStats{50, 1}) {
		t.Fatal(d)
	}
	if delta(&b, a) != nil || delta(nil, a) != nil {
		t.Fatal("counter reset")
	}
	for _, text := range []string{"", "Tcp: OutSegs\nTcp: 1", "Tcp: OutSegs RetransSegs\nTcp: -1 2", "Tcp: OutSegs RetransSegs\nTcp: 1"} {
		if parseTCP(text) != nil {
			t.Fatal(text)
		}
	}
}

func TestIndependentClocks(t *testing.T) {
	cfg := config{Rate: 1, Workers: 1, Windows: 1}
	b := batch{start: time.Now(), slots: []transfer{{rtt: time.Millisecond}}}
	w := cfg.summarize(&b, snapshot{}, snapshot{Remote: true, At: 1, Cycles: 100, Ends: []int64{b.start.UnixNano()}})
	if w.WithGCEnd != 0 || w.MaxRTTWithGCEnd || w.HistoryTruncated || w.SampleOffsetUS != 0 || w.GC != 100 {
		t.Fatal(w)
	}
	var out strings.Builder
	report{Edge: &edgeInfo{}, Windows: []window{w}}.summary(&out)
	if !strings.Contains(out.String(), "GC overlap unavailable") {
		t.Fatal(out.String())
	}
}

func testPair(t *testing.T) (tls.Certificate, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{testName}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := clientTLS(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, tc
}

func TestEdge(t *testing.T) {
	for _, backend := range []string{"read", "standard", "direct"} {
		for _, noReuse := range []bool{false, true} {
			if backend == "direct" && noReuse {
				continue
			}
			t.Run(fmt.Sprintf("%s/noReuse=%t", backend, noReuse), func(t *testing.T) {
				ln, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				pair, tc := testPair(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					done <- serveEdge(ctx, peerListener{ln, netip.MustParseAddr("127.0.0.1")}, pair, edgeOptions{backend: backend, pooled: backend != "direct", noReuse: noReuse})
				}()
				c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp4", ln.Addr().String(), tc)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				cl := client{Conn: c, reader: bufio.NewReader(c), buf: make([]byte, largeSize)}
				for _, cfg := range []config{{Workers: 1, JSON: true}, {Workers: 1, Text: true}, {Workers: 1, Mixed: true}} {
					for i := 0; i < 2; i++ {
						if err := cfg.request(t.Context(), cl, i); err != nil {
							t.Fatal(err)
						}
					}
				}
				fmt.Fprint(c, "GET /_soak/sample HTTP/1.1\r\nHost: test\r\n\r\n")
				res, err := http.ReadResponse(cl.reader, nil)
				if err != nil {
					t.Fatal(err)
				}
				var v reading
				err = json.NewDecoder(res.Body).Decode(&v)
				res.Body.Close()
				if err != nil || v.Edge.Backend != backend || v.Edge.Pooled != (backend != "direct") || v.Stats.Procs < 1 || len(v.Stats.Ends) > 0 {
					t.Fatal(v, err)
				}
				if n := v.Stats.UpstreamDials; backend == "direct" {
					if n != 0 || v.Edge.Upstream != "" {
						t.Fatal("direct endpoint used a proxy")
					}
				} else if n == 0 || (noReuse && n != 6) || (!noReuse && n >= 6) {
					t.Fatalf("unexpected upstream dial count %d", n)
				}
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestDirectFlags(t *testing.T) {
	for _, flag := range []string{"-unpooled", "-no-reuse"} {
		err := edgeCommand([]string{"-listen", "127.0.0.1:0", "-peer", "127.0.0.1", "-backend", "direct", flag})
		if err == nil || !strings.Contains(err.Error(), "no upstream") {
			t.Fatalf("unexpected result for %s: %v", flag, err)
		}
	}
}

func TestDirectAllocationSummary(t *testing.T) {
	r := report{
		Config:  config{Protocol: "h2", Workers: 4},
		Edge:    &edgeInfo{Backend: "direct"},
		Warmup:  window{AllocatedBytes: 1000, AllocatedObjects: 8},
		Windows: []window{{Verified: 1, AllocatedBytes: 120, AllocatedObjects: 4}, {Verified: 3, AllocatedBytes: 280, AllocatedObjects: 6}},
	}
	var out strings.Builder
	r.summary(&out)
	if strings.Contains(out.String(), "proxy") || !strings.Contains(out.String(), "100.0 bytes, 2.50 objects") {
		t.Fatal(out.String())
	}
}

// An otherwise valid reply from the standard fallback must invalidate the
// entire native run. Keep this independent of timing and load thresholds.
func TestTypedEdgeHandoff(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	pair, tc := testPair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveEdge(ctx, ln, pair, edgeOptions{backend: "typed-read", pooled: true}) }()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp4", ln.Addr().String(), tc)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	get := func(path, extra string) []byte {
		t.Helper()
		if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: test\r\n%s\r\n", path, extra); err != nil {
			t.Fatal(err)
		}
		r, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("reply %d: %v", r.StatusCode, err)
		}
		return body
	}
	for i, extra := range []string{"", "X-Probe: diagnostic\r\n", ""} {
		it := items[i%2]
		if body := get(it.path, extra); string(body) != string(it.body) {
			t.Fatalf("wrong item %q", body)
		}
		var v reading
		if err := json.Unmarshal(get("/_soak/sample", ""), &v); err != nil {
			t.Fatal(err)
		}
		err := v.Edge.checkTyped(config{Protocol: "h1", JSON: true})
		if (err == nil) != (i == 0) || v.Edge.Backend != "typed-read" {
			t.Fatalf("step %d: %+v %v", i, v.Edge, err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTypedEdgeRequirements(t *testing.T) {
	for _, name := range []string{"typed-read", "typed-standard"} {
		info := edgeInfo{Backend: name, Upstream: "keep-alive"}
		if info.checkTyped(config{Protocol: "h2"}) == nil || info.checkTyped(config{JSON: true}) == nil {
			t.Fatal("accepted wrong workload")
		}
		err := edgeCommand([]string{"-listen", "127.0.0.1:0", "-peer", "127.0.0.1", "-backend", name, "-no-reuse"})
		if err == nil || !strings.Contains(err.Error(), "keep-alive") {
			t.Fatal(err)
		}
	}
}
