package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// readExactBody reserves one extra byte to detect an oversized response.
// Require a clean EOF even if the expected payload arrived in full.
func readExactBody(r io.Reader, scratch []byte) ([]byte, error) {
	for used := 0; used < len(scratch); {
		n, err := r.Read(scratch[used:])
		used += n
		if err == io.EOF && used == len(scratch)-1 {
			return scratch[:used], nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
	return nil, fmt.Errorf("response exceeds expected length")
}

// The response check never receives a server name. Every target within
// a workload must meet the same contract.
var productionHost string
var checkResponse func(*http.Response, []byte, string) error

// A case can only connect to a listener created by the benchmark.
type activeCase struct {
	name, url string
	test      workload
}

func start(t target) ([]activeCase, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = t.server.Serve(ln)
	}()
	closeServer := func() {
		_ = t.server.Close()
		_ = ln.Close()
		<-done
	}
	var cases []activeCase
	for _, test := range t.tests {
		cases = append(cases, activeCase{t.name + "/" + test.name, "http://" + ln.Addr().String() + test.path, test})
	}
	return cases, closeServer, nil
}

func (c activeCase) request(ctx context.Context, client *http.Client) error {
	method := "GET"
	if c.test.body != "" {
		method = "POST"
	}
	r, err := http.NewRequestWithContext(ctx, method, c.url, strings.NewReader(c.test.body))
	if err != nil {
		return err
	}
	if productionHost != "" {
		r.Host = productionHost
	}
	if c.test.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.test.media == "text/html" {
		r.Header.Set("Accept", "text/html")
	}
	resp, err := client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	const maxBody = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(data) > maxBody {
		return fmt.Errorf("response exceeds %d bytes", maxBody)
	}
	if checkResponse != nil {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
		}
		return checkResponse(resp, data, c.test.want)
	}
	if productionHost != "" {
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			len(resp.Header.Get("X-Request-Id")) != 26 || resp.Header.Get("Content-Security-Policy") == "" {
			return fmt.Errorf("missing production response headers")
		}
	}
	media, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if resp.StatusCode != 200 || media != c.test.media || string(bytes.TrimSpace(data)) != c.test.want {
		return fmt.Errorf("unexpected HTTP %d, media %q, body %.120q", resp.StatusCode, media, data)
	}
	return nil
}

type sample struct {
	RPS float64 `json:"rps"`
	P50 float64 `json:"p50_us"`
	P95 float64 `json:"p95_us"`
	P99 float64 `json:"p99_us"`
}

func middle(data []float64) float64 {
	values := slices.Clone(data)
	slices.Sort(values)
	return (values[(len(values)-1)/2] + values[len(values)/2]) / 2
}

// relativeMAD reports median absolute deviation as a percentage of
// median throughput. The input is a nonempty series of positive rates.
// Preserve round order so the raw report still supports paired analysis.
func relativeMAD(rates []float64) float64 {
	center := middle(rates)
	deviations := make([]float64, len(rates))
	for i, rate := range rates {
		deviations[i] = math.Abs(rate - center)
	}
	return 100 * middle(deviations) / center
}

// upperTailUS uses nearest rank on a nonempty sorted sample. For p99.99
// the tail fraction is 1/10000. Counting from the end avoids n*9999.
func upperTailUS(sorted []time.Duration, denominator int) float64 {
	return float64(sorted[len(sorted)-1-len(sorted)/denominator]) / float64(time.Microsecond)
}

func summarize(latency []time.Duration, elapsed time.Duration) sample {
	slices.Sort(latency)
	percentile := func(p int) float64 {
		i := (len(latency)*p+99)/100 - 1
		return float64(latency[i]) / float64(time.Microsecond)
	}
	return sample{float64(len(latency)) / elapsed.Seconds(), percentile(50), percentile(95), percentile(99)}
}

// Each worker has one outstanding request. All workers finish warming their
// connections before timing starts. A bad response invalidates the entire run.
func (c activeCase) measure(parent context.Context, cfg settings) (sample, error) {
	return c.measureWithBaseline(parent, cfg, nil)
}

func (c activeCase) measureWithBaseline(parent context.Context, cfg settings, baseline func() error) (sample, error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	transport := &http.Transport{MaxIdleConnsPerHost: cfg.Workers, DisableCompression: true}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	durations := make([]time.Duration, cfg.Requests)
	var ready, done sync.WaitGroup
	begin := make(chan struct{})
	ready.Add(cfg.Workers)
	for worker := range cfg.Workers {
		done.Go(func() {
			for i := worker; i < cfg.Warmup && ctx.Err() == nil; i += cfg.Workers {
				if err := c.request(ctx, client); err != nil {
					cancel(err)
				}
			}
			ready.Done()
			<-begin
			for i := worker; i < cfg.Requests && ctx.Err() == nil; i += cfg.Workers {
				start := time.Now()
				err := c.request(ctx, client)
				durations[i] = time.Since(start)
				if err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	ready.Wait()
	if baseline != nil && ctx.Err() == nil {
		if err := baseline(); err != nil {
			cancel(err)
		}
	}
	start := time.Now()
	close(begin)
	done.Wait()
	elapsed := time.Since(start)
	if err := context.Cause(ctx); err != nil {
		return sample{}, fmt.Errorf("%s: %w", c.name, err)
	}
	return summarize(durations, elapsed), nil
}
