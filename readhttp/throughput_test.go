package readhttp_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"shanraq.com/readhttp"
)

func TestMixedResponseSizes(t *testing.T) {
	payload := bytes.Repeat([]byte("abcD"), 1<<18)
	sizes := []int{4096, 65536, 65537, 1 << 20, 1 << 20, 1, 65536}
	i := 0
	_, dial := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := payload[:sizes[i]]
		i++
		w.Header().Set("Content-Length", "1")
		w.Write(data[:1])
		w.Write(data[1:])
	}))
	c := dial()
	br := bufio.NewReader(c)
	for j, size := range sizes {
		method, extra := "GET", ""
		if j == 3 {
			method = "HEAD"
		}
		if j == len(sizes)-1 {
			extra = "Connection: close\r\n"
		}
		fmt.Fprintf(c, "%s / HTTP/1.1\r\nHost: local\r\n%s\r\n", method, extra)
		r, body := receive(t, br, method)
		want := payload[:size]
		if method == "HEAD" {
			want = nil
		}
		if r.StatusCode != 200 || r.ContentLength != int64(size) || r.Close != (extra != "") ||
			r.Header.Get("Content-Type") != "text/plain; charset=utf-8" || body != string(want) {
			t.Fatalf("response %d: status %d, length %d, received %d", j, r.StatusCode, r.ContentLength, len(body))
		}
	}
	expectClosed(t, c)
}

// Include both sides of a real persistent TCP connection. Use a fixed
// payload to isolate transfer costs from JSON generation and storage.
func BenchmarkResponseTransfer(b *testing.B) {
	for _, size := range []int{256, 32768, 65536, 262144} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			data := bytes.Repeat([]byte("x"), size)
			s := &readhttp.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write(data)
			})}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				b.Fatal(err)
			}
			defer ln.Close()
			go s.Serve(ln)
			defer s.Close()
			c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
			if err != nil {
				b.Fatal(err)
			}
			defer c.Close()
			if err := c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				b.Fatal(err)
			}
			br, buf, req := bufio.NewReader(c), make([]byte, size), []byte(get)
			b.ReportAllocs()
			b.SetBytes(int64(size))
			for b.Loop() {
				if _, err := c.Write(req); err != nil {
					b.Fatal(err)
				}
				r, err := http.ReadResponse(br, nil)
				if err != nil {
					b.Fatal(err)
				}
				_, err = io.ReadFull(r.Body, buf)
				r.Body.Close()
				if err != nil || r.StatusCode != 200 || r.ContentLength != int64(size) || !bytes.Equal(buf, data) {
					b.Fatalf("invalid %d-byte response: %v", size, err)
				}
			}
		})
	}
}
