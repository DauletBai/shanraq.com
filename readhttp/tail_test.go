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

	"shanraq.com/readhttp"
)

// One permanent TCP connection per worker. No transport pool, retries,
// pipelining or admission limits. The mixed case staggers the large
// responses so small requests compete with transfers on other sockets.
func BenchmarkPersistentTail(b *testing.B) {
	for _, workers := range []int{8, 128} {
		for _, mode := range []string{"Small", "Mixed"} {
			b.Run(fmt.Sprintf("%s/%d", mode, workers), func(b *testing.B) {
				runTransfers(b, workers, b.N, mode == "Mixed")
			})
		}
	}
}

func TestConcurrentTransfers(t *testing.T) {
	runTransfers(t, 16, 512, true)
}

func runTransfers(t testing.TB, workers, count int, mixed bool) {
	// Go probes the benchmark with one operation before the full batch.
	// Do not open sockets for workers with no requests in that probe.
	workers = min(workers, count)
	b, _ := t.(*testing.B)
	isLarge := func(i int) bool { return mixed && (i/workers+i%workers)%16 == 0 }
	const large = 256 << 10
	payloads := make([][]byte, 8)
	for i := range payloads {
		payloads[i] = bytes.Repeat([]byte{byte('A' + i)}, large)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.URL.Path[1:])
		if err != nil || id < 0 || id >= len(payloads) {
			w.WriteHeader(400)
			return
		}
		body := payloads[id]
		if r.URL.RawQuery != "large" {
			body = body[:128]
		}
		w.Write(body)
	})
	s := &readhttp.Server{Handler: h}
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
			smallReq := fmt.Appendf(nil, "GET /%d HTTP/1.1\r\nHost: test\r\nAccept: */*\r\n\r\n", id)
			bigReq := fmt.Appendf(nil, "GET /%d?large HTTP/1.1\r\nHost: test\r\nAccept: */*\r\n\r\n", id)
			c, err := net.DialTimeout("tcp4", ln.Addr().String(), 5*time.Second)
			if err != nil {
				t.Error(err)
				ready.Done()
				return
			}
			defer c.Close()
			br := bufio.NewReader(c)
			buf := make([]byte, large)
			request := func(big bool) error {
				req, want := smallReq, payloads[id][:128]
				if big {
					req, want = bigReq, payloads[id]
				}
				if _, err := c.Write(req); err != nil {
					return err
				}
				resp, err := http.ReadResponse(br, nil)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				if resp.StatusCode != 200 || resp.ContentLength != int64(len(want)) {
					return fmt.Errorf("unexpected response: %d, %d bytes", resp.StatusCode, resp.ContentLength)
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
	for name, times := range map[string][]time.Duration{"small": small, "large": big} {
		if len(times) == 0 {
			continue
		}
		slices.Sort(times)
		b.ReportMetric(float64(times[(99*len(times)-1)/100])/1e3, name+"-p99-us")
		b.ReportMetric(float64(times[(999*len(times)-1)/1000])/1e3, name+"-p999-us")
		b.ReportMetric(float64(times[len(times)-1])/1e3, name+"-max-us")
	}
}
