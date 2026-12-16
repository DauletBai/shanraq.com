package main

import (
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
	for _, path := range []string{"/", "/docs", "/benchmarks"} {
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

var siteLoad = flag.Bool("site-load", false, "exercise the website through a local HTTP server")

// TestSiteLoad checks the full response against a reference from the same build.
// Timing includes the client, network, body read and verification.
func TestSiteLoad(t *testing.T) {
	if !*siteLoad {
		t.Skip("use -site-load for the loopback load test")
	}
	const clients, requests = 16, 600
	paths := []string{"/", "/docs", "/benchmarks"}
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
