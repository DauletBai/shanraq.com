package readhttp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"
	"testing"

	"shanraq.com/internal/respond"
)

// Exercise the monitored public path with exact-match routes. Alternate
// payloads so reusing an earlier encoded response fails the replay.
type listReplay struct {
	replayConn
	want [2][]byte
}

func (c *listReplay) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	c.left--
	return copy(p, "GET /items HTTP/1.1\r\nHost: example.test\r\n\r\n"), nil
}

func (c *listReplay) Write(p []byte) (int, error) {
	if !bytes.HasPrefix(p, []byte("HTTP/1.1 200 OK\r\n")) || !bytes.HasSuffix(p, c.want[c.replies%2]) {
		c.bad = true
	}
	c.replies++
	return len(p), nil
}

func runListReplay[T any](b *testing.B, lists [2][]T) {
	wire := &listReplay{}
	for i, data := range lists {
		body, err := json.Marshal(data)
		if err != nil {
			b.Fatal(err)
		}
		wire.want[i] = append([]byte("\r\n\r\n"), body...)
	}
	h, mux := monitorRoute(respond.NewLookup("/items", func(context.Context, string) ([]T, error) {
		return lists[wire.replies%2], nil
	}, nil))
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close()
	ctx, cancel := context.WithCancel(b.Context())
	defer cancel()
	wire.left = b.N
	b.ReportAllocs()
	b.ResetTimer()
	s.serveConn(ctx, &connection{Conn: wire, cancel: cancel})
	b.StopTimer()
	if wire.bad || wire.replies != b.N {
		b.Fatalf("bad list replay: %d/%d", wire.replies, b.N)
	}
}

func BenchmarkNativeListLifecycle(b *testing.B) {
	type label struct {
		Name string `json:"name"`
	}
	type translation struct {
		Original string `json:"original"`
		Local    string `json:"local"`
	}
	type product struct {
		ID     int    `json:"id"`
		Title  string `json:"title"`
		Active bool   `json:"active"`
	}
	var labels [2][]label
	var translations [2][]translation
	var products [2][]product
	for i := range labels {
		for j := range 20 {
			n := 20*i + j + 1
			title := "Tea " + strconv.Itoa(n)
			labels[i] = append(labels[i], label{title})
			translations[i] = append(translations[i], translation{title, "Шай " + strconv.Itoa(n)})
			products[i] = append(products[i], product{n, title, n%2 == 0})
		}
	}
	b.Run("Labels", func(b *testing.B) { runListReplay(b, labels) })
	b.Run("Translations", func(b *testing.B) { runListReplay(b, translations) })
	b.Run("Products", func(b *testing.B) { runListReplay(b, products) })
}
