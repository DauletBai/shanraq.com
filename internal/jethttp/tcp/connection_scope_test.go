package tcp

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"shanraq.com/internal/jethttp"
)

func TestPipelineRetainsRequestIdentity(t *testing.T) {
	for _, polling := range []bool{false, true} {
		const count = 35
		var saved []context.Context
		handler := func(ctx context.Context, in Input) Reply {
			if RequestID(ctx) != in.ID || ctx.Err() != nil {
				t.Error("lost live request")
			}
			_, grouped := ctx.(*groupedContext)
			if grouped != (polling && len(saved) >= 9) {
				t.Error("wrong context mode", polling, len(saved))
			}
			saved = append(saved, ctx)
			return Reply{Status: 204}
		}
		s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, Polling: polling, BatchReads: true}, Resource{Get: handler}.Routes("/items"))
		if err != nil {
			t.Fatal(err)
		}
		c := &batchConn{input: []string{strings.Repeat(readOne, count)}}
		s.serveConn(t.Context(), c, &connection{})
		if len(saved) != count {
			t.Fatal("missing request", len(saved))
		}
		r := bufio.NewReader(strings.NewReader(strings.Join(c.writes, "")))
		seen := map[string]bool{}
		for i, ctx := range saved {
			res, err := http.ReadResponse(r, nil)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			id := res.Header.Get("X-Request-Id")
			if res.StatusCode != 204 || len(id) != 26 || seen[id] || RequestID(ctx) != id || context.Cause(ctx) != context.Canceled {
				t.Fatal("lost response identity", i)
			}
			seen[id] = true
		}
	}
}

// One operation is a whole sequence of dispatches on a fresh cursor.
// Include unused IDs at block boundaries, exclude TCP setup and framing.
func BenchmarkConnectionScopes(b *testing.B) {
	h := func(ctx context.Context, in Input) Reply {
		if ctx.Err() != nil || RequestID(ctx) != in.ID {
			b.Fatal("scope")
		}
		return Reply{Status: 204}
	}
	s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, Polling: true}, Resource{Delete: h}.Routes("/items"))
	if err != nil {
		b.Fatal(err)
	}
	parent, stop := context.WithTimeout(context.Background(), time.Hour)
	defer stop()
	req := jethttp.Request{Path: []byte("/items/1"), Host: []byte("example.test")}
	for _, n := range []int{1, 2, 9, 10, 17, 25, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ids := requestIDs{parent: parent}
				for range n {
					r, _ := s.api.run(parent, req, "DELETE", nil, &jethttp.Fields{}, s.options, &ids)
					if r.Status != 204 {
						b.Fatal(r.Status)
					}
				}
			}
		})
	}
}
