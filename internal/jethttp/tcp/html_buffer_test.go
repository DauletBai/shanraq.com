package tcp

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/jettest"
)

func TestPageScratchPipeline(t *testing.T) {
	for _, batch := range []bool{true, false} {
		calls := 0
		handler := func(_ context.Context, in Input) Reply {
			calls++
			dst := in.HTMLBuffer()
			if len(dst) != 0 || cap(dst) != 4096 || in.HTMLBuffer() != nil {
				t.Error("buffer must have a single borrower")
			}
			if !bytes.Equal(dst[:cap(dst)], make([]byte, 4096)) {
				t.Error("data from previous request")
			}
			dst = append(dst, "row-"...)
			dst = append(dst, in.Param...)
			if calls == 1 {
				dst[:cap(dst)][4095] = 42
			}
			return TextPage(dst, false)
		}
		s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: batch}, Resource{Get: handler}.Routes("/items"))
		if err != nil {
			t.Fatal(err)
		}
		c := &batchConn{input: []string{readOne + "HEAD /items/2 HTTP/1.1\r\nHost: example.test\r\n\r\n" + strings.Replace(readOne, "/1", "/3", 1)}}
		state := &connection{}
		if state.page.buf != nil {
			t.Fatal("eager allocation")
		}
		s.serveConn(t.Context(), c, state)
		if calls != 3 || batch && len(c.writes) != 1 {
			t.Fatal("wrong dispatch", calls, len(c.writes))
		}
		r := bufio.NewReader(strings.NewReader(strings.Join(c.writes, "")))
		for i, m := range []string{"GET", "HEAD", "GET"} {
			res, body := jettest.Read(t, r, m, 200)
			if body != []string{"row-1", "", "row-3"}[i] || res.Header.Get("Content-Length") != "5" {
				t.Fatal(i, body, res)
			}
		}
	}
}

func TestLargePageSizes(t *testing.T) {
	in := Input{page: &pageScratch{}}
	for _, n := range []int{-1, 0, jethttp.MaxBody + 1} {
		if BorrowHTML(&in, n) != nil || in.page.used.Load() {
			t.Fatalf("invalid size %d claimed memory", n)
		}
	}
	for limit := 8192; limit <= jethttp.MaxBody; limit *= 2 {
		for _, n := range []int{limit/2 + 1, limit} {
			in := Input{page: &pageScratch{}}
			b := BorrowHTML(&in, n)
			if len(b) != 0 || cap(b) != n || len(in.page.large.buf) != limit || in.page.buf != nil {
				t.Fatalf("wrong staging area for %d bytes", n)
			}
			if in.HTMLBuffer() != nil || BorrowHTML(&in, n) != nil {
				t.Fatal("second claim succeeded")
			}
			if !bytes.Equal(b[:n], make([]byte, n)) {
				t.Fatal("prior page still visible")
			}
			copy(b[:n], "private")
			b[:n][n-1] = '!'
			in.page.releaseLarge()
			if in.page.large != nil || in.HTMLBuffer() != nil {
				t.Fatal("release retained the page or reopened the claim")
			}
		}
	}
}

func TestLargePageBurst(t *testing.T) {
	// Exhaust the largest bin, then overfill it. Only the fixed number of
	// cleared buffers should be available to unrelated connections.
	bin := pageBins[len(pageBins)-1]
	active := make([]pageScratch, cap(bin)+2)
	for i := range active {
		b := BorrowHTML(&Input{page: &active[i]}, jethttp.MaxBody)
		b[:cap(b)][i] = '!'
	}
	for i := range active {
		active[i].releaseLarge()
	}
	if len(bin) != cap(bin) {
		t.Fatal("idle buffer count", len(bin))
	}
	zeros := make([]byte, jethttp.MaxBody)
	for range cap(bin) {
		if !bytes.Equal((<-bin).buf, zeros) {
			t.Fatal("returned buffer contained private bytes")
		}
	}
}

func TestLargePageReleaseAfterDispatch(t *testing.T) {
	for _, batch := range []bool{true, false} {
		calls := 0
		handler := func(_ context.Context, in Input) Reply {
			calls++
			if in.page.large != nil {
				t.Error("previous page retained")
			}
			dst := BorrowHTML(&in, 8192)
			if cap(dst) != 8192 {
				t.Error("missing buffer")
			}
			dst = append(dst, "private"...)
			switch calls {
			case 1:
				return TextPage([]byte("replacement"), false)
			case 2:
				panic("failed render")
			}
			return TextPage(dst, false)
		}
		s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: batch}, Resource{Get: handler}.Routes("/items"))
		if err != nil {
			t.Fatal(err)
		}
		state := &connection{}
		c := &batchConn{input: []string{strings.Repeat(readOne, 3)}}
		s.serveConn(t.Context(), c, state)
		if calls != 3 || state.page.large != nil || state.page.buf != nil {
			t.Fatal("large buffer survived dispatch or handler skipped")
		}
		r := bufio.NewReader(strings.NewReader(strings.Join(c.writes, "")))
		for i, code := range []int{200, 500, 200} {
			_, body := jettest.Read(t, r, "GET", code)
			if body != []string{"replacement", `{"error":"internal_error"}`, "private"}[i] {
				t.Fatal("incorrect page", i, body)
			}
		}
	}
}

func TestConcurrentPageOwnership(t *testing.T) {
	// Force more simultaneous borrowers than the bin can retain.
	const clients = 24
	var ready, done sync.WaitGroup
	ready.Add(clients)
	for i := range clients {
		done.Go(func() {
			in := Input{page: &pageScratch{}}
			defer in.page.releaseLarge()
			want := bytes.Repeat([]byte{byte(i + 1)}, 12345)
			got := append(BorrowHTML(&in, len(want)), want...)
			ready.Done()
			ready.Wait()
			if in.page.large == nil || !bytes.Equal(got, want) {
				t.Error("lost exclusive storage")
			}
		})
	}
	done.Wait()
}

func TestPageScratchConcurrentClaim(t *testing.T) {
	if (Input{}).HTMLBuffer() != nil {
		t.Fatal("detached input")
	}
	in := Input{page: &pageScratch{}}
	var owners atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if b := in.HTMLBuffer(); b != nil {
				owners.Add(1)
				b = append(b, make([]byte, 8192)...)
				if len(b) != 8192 {
					t.Error("unexpected body size")
				}
			}
		})
	}
	wg.Wait()
	if owners.Load() != 1 || cap(in.page.buf) != 4096 {
		t.Fatal("wrong ownership or unbounded retained capacity")
	}
}
