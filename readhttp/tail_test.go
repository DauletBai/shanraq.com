package readhttp_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

// One permanent TCP connection per worker. No transport pool, retries,
// pipelining or admission limits. The mixed case staggers the large
// responses so small requests compete with transfers on other sockets.
func BenchmarkPersistentTail(b *testing.B) {
	for _, workers := range []int{8, 128} {
		for _, mode := range []string{"Small", "Mixed"} {
			b.Run(fmt.Sprintf("%s/%d", mode, workers), func(b *testing.B) {
				runTransfers(b, workers, b.N, transferCase{size: 128, mixed: mode == "Mixed"})
			})
		}
	}
}

func TestConcurrentTransfers(t *testing.T) {
	t.Run("mixed", func(t *testing.T) {
		runTransfers(t, 16, 512, transferCase{size: 128, mixed: true})
	})
	t.Run("shared medium bodies", func(t *testing.T) {
		runTransfers(t, 32, 512, transferCase{size: 24 << 10})
	})
	t.Run("monitored text", func(t *testing.T) {
		runTransfers(t, 8, 128, transferCase{size: 32 << 10, text: true})
	})
	t.Run("HEAD", func(t *testing.T) {
		runTransfers(t, 8, 128, transferCase{size: 1 << 20, head: true})
	})
}

type transferCase struct {
	size              int
	mixed, head, text bool
}

// Exercise the same persistent TCP connections with fixed body sizes.
// The text case also measures forwarding through the request monitor.
func BenchmarkHTTPTransport(b *testing.B) {
	for _, tc := range []struct {
		name string
		spec transferCase
	}{
		{"GET-256", transferCase{size: 256}},
		{"GET-8K", transferCase{size: 8 << 10}},
		{"GET-24K", transferCase{size: 24 << 10}},
		{"GET-32K", transferCase{size: 32 << 10}},
		{"GET-60K", transferCase{size: 60 << 10}},
		{"GET-256K", transferCase{size: 256 << 10}},
		{"Text-32K", transferCase{size: 32 << 10, text: true}},
		{"HEAD-1M", transferCase{size: 1 << 20, head: true}},
	} {
		b.Run(tc.name, func(b *testing.B) { runTransfers(b, 8, b.N, tc.spec) })
	}
}

func runTransfers(t testing.TB, workers, count int, spec transferCase) {
	// Go probes the benchmark with one operation before the full batch.
	// Do not open sockets for workers with no requests in that probe.
	workers = min(workers, count)
	b, _ := t.(*testing.B)
	isLarge := func(i int) bool { return spec.mixed && (i/workers+i%workers)%16 == 0 }
	large := spec.size
	if spec.mixed {
		large = 256 << 10
	}
	method := http.MethodGet
	var headRequest *http.Request
	if spec.head {
		method = http.MethodHead
		headRequest = &http.Request{Method: method}
	}
	var text [8]string
	payloads := make([][]byte, 8)
	for i := range payloads {
		payloads[i] = bytes.Repeat([]byte{byte('A' + i)}, large)
		if spec.text {
			text[i] = string(payloads[i])
		}
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.URL.Path[1:])
		if err != nil || id < 0 || id >= len(payloads) {
			w.WriteHeader(400)
			return
		}
		if spec.text {
			io.WriteString(w, text[id])
			return
		}
		body := payloads[id]
		if r.URL.RawQuery != "large" {
			body = body[:spec.size]
		}
		w.Write(body)
	})
	s := &readhttp.Server{Handler: h}
	if spec.text {
		s.Handler = observe.New(observe.Options{}).Measure(h)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go s.Serve(ln)
	defer s.Close()
	samples := make([]time.Duration, count)
	var ready, done sync.WaitGroup
	ready.Add(workers)
	begin := make(chan struct{})
	for worker := range workers {
		done.Go(func() {
			id := worker % len(payloads)
			smallReq := fmt.Appendf(nil, "%s /%d HTTP/1.1\r\nHost: test\r\nAccept: */*\r\n\r\n", method, id)
			bigReq := fmt.Appendf(nil, "GET /%d?large HTTP/1.1\r\nHost: test\r\nAccept: */*\r\n\r\n", id)
			c, err := net.DialTimeout("tcp4", ln.Addr().String(), 5*time.Second)
			if err != nil {
				t.Error(err)
				ready.Done()
				return
			}
			defer c.Close()
			br := bufio.NewReader(c)
			var buf []byte
			if !spec.head {
				buf = make([]byte, large)
			}
			request := func(big bool) error {
				req, want := smallReq, payloads[id][:spec.size]
				if big {
					req, want = bigReq, payloads[id]
				}
				if _, err := c.Write(req); err != nil {
					return err
				}
				resp, err := http.ReadResponse(br, headRequest)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				if resp.StatusCode != 200 || resp.ContentLength != int64(len(want)) {
					return fmt.Errorf("unexpected response: %d, %d bytes", resp.StatusCode, resp.ContentLength)
				}
				if spec.head {
					if resp.Body != http.NoBody {
						return fmt.Errorf("unexpected HEAD body")
					}
					return nil
				}
				if _, err := io.ReadFull(resp.Body, buf[:len(want)]); err != nil {
					return err
				}
				if !bytes.Equal(buf[:len(want)], want) {
					return fmt.Errorf("incorrect response for worker %d", worker)
				}
				return nil
			}
			err = c.SetDeadline(time.Now().Add(time.Minute))
			if err == nil {
				err = request(false)
			}
			ready.Done()
			<-begin
			if err != nil {
				t.Error(err)
				return
			}
			for i := worker; i < count; i += workers {
				big := isLarge(i)
				start := time.Now()
				err := request(big)
				samples[i] = time.Since(start)
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	ready.Wait()
	if b != nil {
		b.ReportAllocs()
		b.ResetTimer()
	}
	close(begin)
	done.Wait()
	if b == nil {
		return
	}
	b.StopTimer()
	b.ReportMetric(float64(count)/b.Elapsed().Seconds(), "req/s")
	var small, big []time.Duration
	for i, v := range samples {
		if isLarge(i) {
			big = append(big, v)
		} else {
			small = append(small, v)
		}
	}
	label := "small"
	if spec.size != 128 {
		label = "response"
	}
	for name, times := range map[string][]time.Duration{label: small, "large": big} {
		if len(times) == 0 {
			continue
		}
		slices.Sort(times)
		b.ReportMetric(float64(times[(99*len(times)-1)/100])/1e3, name+"-p99-us")
		b.ReportMetric(float64(times[(999*len(times)-1)/1000])/1e3, name+"-p999-us")
		b.ReportMetric(float64(times[len(times)-1])/1e3, name+"-max-us")
	}
}
