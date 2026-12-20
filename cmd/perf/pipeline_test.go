package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"shanraq.com/readhttp"
)

// The optional comparison module registers its own server factory.
var pipelineTargets = []func() target{
	func() target { return pipelineTarget(false) },
	func() target { return pipelineTarget(true) },
}

func pipelineTarget(batch bool) target {
	m := &readhttp.PublicMux{BatchWrites: batch}
	readhttp.GetJSON(m, "/items/{id}", func(_ context.Context, id string) (item, error) {
		return item{id}, nil
	})
	return target{fmt.Sprintf("batch=%t", batch), &readhttp.Server{Handler: m}, []workload{lookup}}
}

// One operation is one response. Latency covers the entire group, from
// sending its requests through validating its final response.
func BenchmarkPipelineTCP(b *testing.B) {
	offset, _ := strconv.ParseUint(os.Getenv("PIPELINE_ROUND"), 10, 16)
	for _, clients := range []int{1, 32, 128} {
		for _, depth := range []int{1, 8} {
			for i := range pipelineTargets {
				build := pipelineTargets[(i+int(offset))%len(pipelineTargets)]
				name := fmt.Sprintf("clients=%d/depth=%d/%s", clients, depth, build().name)
				b.Run(name, func(b *testing.B) {
					runPipeline(b, clients, depth, build())
				})
			}
		}
	}
}

func runPipeline(b *testing.B, clients, depth int, server target) {
	cases, stop, err := start(server)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(stop)
	u, err := url.Parse(cases[0].url)
	if err != nil {
		b.Fatal(err)
	}
	host := productionHost
	if host == "" {
		host = "test"
	}
	var payload []byte
	var ends []int
	var bodies []string
	for i := range depth {
		id := fmt.Sprint(42 + i)
		payload = append(payload, "GET /items/"+id+" HTTP/1.1\r\nHost: "+host+"\r\n\r\n"...)
		ends = append(ends, len(payload))
		bodies = append(bodies, `{"id":"`+id+`"}`)
	}
	exchange := func(c net.Conn, br *bufio.Reader, n int) error {
		if _, err := c.Write(payload[:ends[n-1]]); err != nil {
			return err
		}
		for _, want := range bodies[:n] {
			r, err := http.ReadResponse(br, nil)
			if err != nil {
				return err
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body.Close()
			if checkResponse != nil && err == nil && r.StatusCode == http.StatusOK {
				if err := checkResponse(r, body, want); err != nil {
					return err
				}
				continue
			}
			media, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
			if err != nil || r.StatusCode != 200 || media != "application/json" || string(body) != want {
				return fmt.Errorf("unexpected response %s %q %q for %q (%v)", r.Status, media, body, want, err)
			}
		}
		return nil
	}

	wait := make(chan struct{})
	var workers sync.WaitGroup
	times := make([]time.Duration, (b.N+depth-1)/depth)
	var cold time.Duration
	type client struct {
		conn   net.Conn
		reader *bufio.Reader
	}
	pool := make([]client, min(clients, len(times)))
	for i := range pool {
		first := time.Now()
		c, err := net.DialTimeout("tcp4", u.Host, 3*time.Second)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { c.Close() })
		if err := c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			b.Fatal(err)
		}
		br := bufio.NewReader(c)
		if err := exchange(c, br, 1); err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			cold = time.Since(first)
		}
		pool[i] = client{c, br}
	}
	for i, client := range pool {
		workers.Go(func() {
			<-wait
			for j := i; j < len(times); j += clients {
				t := time.Now()
				if err := exchange(client.conn, client.reader, min(depth, b.N-j*depth)); err != nil {
					b.Error(err)
					return
				}
				times[j] = time.Since(t)
			}
		})
	}
	b.ResetTimer()
	close(wait)
	workers.Wait()
	b.StopTimer()
	slices.Sort(times)
	b.ReportMetric(float64(cold)/1e3, "cold-us")
	b.ReportMetric(float64(times[(len(times)*99-1)/100])/1e3, "p99-us")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "req/s")
}
