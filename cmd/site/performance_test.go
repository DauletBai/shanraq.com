package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/api"
	"shanraq.com/config"
)

func benchmarkSite(ctx context.Context) http.Handler {
	mux := new(shanraq.Mux)
	return siteHandler(ctx, mux, api.New(mux, "Tea API", "v1"), true)
}

// BenchmarkSite separates initialization and first render from repeated requests.
func BenchmarkSite(b *testing.B) {
	b.Setenv("SITE_KIT_DIR", "")
	b.Setenv("SITE_STATS_DIR", "")
	ctx := b.Context()
	for _, path := range []string{"/", "/go", "/rust", "/docs", "/benchmarks"} {
		label := path[1:]
		if label == "" {
			label = "home"
		}
		b.Run(label, func(b *testing.B) {
			req := httptest.NewRequest("GET", path, nil)
			for _, cold := range []bool{true, false} {
				name := "Warm"
				if cold {
					name = "Cold"
				}
				b.Run(name, func(b *testing.B) {
					var h http.Handler
					if !cold {
						h = benchmarkSite(ctx)
						h.ServeHTTP(httptest.NewRecorder(), req)
					}
					b.ReportAllocs()
					for b.Loop() {
						if cold {
							h = benchmarkSite(ctx)
						}
						w := httptest.NewRecorder()
						h.ServeHTTP(w, req)
						if w.Code != 200 || w.Body.Len() == 0 {
							b.Fatal("invalid response")
						}
					}
				})
			}
		})
	}
}

// countingWriter models a transport without ReaderFrom. Count bytes without
// keeping a second copy of the response in a recorder on each iteration.
type countingWriter struct {
	header     http.Header
	code, size int
}

func (w *countingWriter) Header() http.Header  { return w.header }
func (w *countingWriter) WriteHeader(code int) { w.code = code }
func (w *countingWriter) Write(p []byte) (int, error) {
	w.size += len(p)
	return len(p), nil
}

// BenchmarkSiteHandler includes routing, host checks, security headers,
// request IDs and metrics. BenchmarkSite measures rendering separately.
func BenchmarkSiteHandler(b *testing.B) {
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.com"}}
	h := shanraq.Handler(cfg, benchmarkSite(b.Context()))
	for _, tc := range []struct{ name, path string }{
		{"Docs", "/docs"}, {"CSS", "/static/site.css"}, {"JSON", "/static/benchmarks-current.json"},
	} {
		base := httptest.NewRequest("GET", tc.path, nil)
		first := httptest.NewRecorder()
		h.ServeHTTP(first, base.Clone(b.Context()))
		tag := first.Header().Get("ETag")
		if first.Code != 200 || first.Body.Len() == 0 || tag == "" {
			b.Fatalf("invalid initial response for %s, status %d", tc.path, first.Code)
		}
		for _, status := range []int{200, 304} {
			b.Run(fmt.Sprintf("%s/%d", tc.name, status), func(b *testing.B) {
				req := base.Clone(b.Context())
				want := first.Body.Len()
				if status == 304 {
					req.Header.Set("If-None-Match", tag)
					want = 0
				}
				w := &countingWriter{header: make(http.Header)}
				r := new(http.Request)
				b.ReportAllocs()
				for b.Loop() {
					*r = *req
					clear(w.header)
					w.code, w.size = 200, 0
					h.ServeHTTP(w, r)
					if w.code != status || w.size != want {
						b.Fatalf("got %d, %d bytes", w.code, w.size)
					}
				}
			})
		}
	}
}

// BenchmarkSiteTransfer includes both ends of a persistent local TLS connection.
// Validate the protocol and the complete body rather than timing headers alone.
func BenchmarkSiteTransfer(b *testing.B) {
	const asset = "static/benchmarks-current.json"
	data, err := publicFiles.ReadFile(asset)
	if err != nil {
		b.Fatal(err)
	}
	want := sha256.Sum256(data)
	for _, major := range []int{1, 2} {
		b.Run(fmt.Sprintf("HTTP%d", major), func(b *testing.B) {
			s := httptest.NewUnstartedServer(shanraq.Handler(config.HTTP{}, benchmarkSite(b.Context())))
			s.EnableHTTP2 = major == 2
			s.StartTLS()
			defer s.Close()
			client := s.Client()
			client.Timeout = 5 * time.Second
			digest := sha256.New()
			var sum [sha256.Size]byte
			fetch := func() {
				resp, err := client.Get(s.URL + "/" + asset)
				if err != nil {
					b.Fatal(err)
				}
				digest.Reset()
				_, err = io.Copy(digest, resp.Body)
				resp.Body.Close()
				if err != nil || resp.StatusCode != 200 || resp.ProtoMajor != major || !bytes.Equal(digest.Sum(sum[:0]), want[:]) {
					b.Fatalf("unexpected transfer %s %s, error %v", resp.Proto, resp.Status, err)
				}
			}
			fetch()
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				fetch()
			}
		})
	}
}

var siteLoad = flag.Bool("site-load", false, "exercise the website through a local HTTP server")

// TestSiteLoad checks the full response against a reference from the same build.
// Timing includes the client, network, body read and verification.
func TestSiteLoad(t *testing.T) {
	if !*siteLoad {
		t.Skip("use -site-load for the loopback load test")
	}
	const clients, requests = 16, 600
	paths := []string{"/", "/go", "/rust", "/docs", "/benchmarks"}
	server := httptest.NewServer(shanraq.Handler(config.HTTP{}, benchmarkSite(t.Context())))
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: clients, DisableCompression: true}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	fetch := func(path string) ([32]byte, error) {
		res, err := client.Get(server.URL + path)
		if err != nil {
			return [32]byte{}, err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 || len(data) == 0 {
			return [32]byte{}, fmt.Errorf("GET %s returned %d, read error %v", path, res.StatusCode, err)
		}
		return sha256.Sum256(data), nil
	}
	reference := map[string][32]byte{}
	for _, path := range paths {
		digest, err := fetch(path)
		if err != nil {
			t.Fatal(err)
		}
		reference[path] = digest
	}
	samples := make([]time.Duration, clients*requests)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range clients {
		wg.Go(func() {
			for j := range requests {
				path := paths[(i+j)%len(paths)]
				begin := time.Now()
				digest, err := fetch(path)
				samples[i*requests+j] = time.Since(begin)
				if err != nil || digest != reference[path] {
					t.Errorf("invalid response on %s: %v", path, err)
					return
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	if t.Failed() {
		return
	}
	slices.Sort(samples)
	t.Logf("%d requests %.0f req/s p50 %v p99 %v max %v", len(samples), float64(len(samples))/elapsed.Seconds(), samples[len(samples)/2-1], samples[len(samples)*99/100-1], samples[len(samples)-1])
}
