package cache_test

import (
	"context"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/cache"
	"shanraq.com/jettmpl"
)

func TestPublicJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cache.NewMemory(32)
		opts := cache.HTTPOptions{TTL: time.Minute, Tags: []string{"catalog"}}
		calls := 0
		next := func(context.Context, shnrq.Input) shnrq.Reply { calls++; return shnrq.JSON(200, calls) }
		h := cache.PublicJSON(c, "catalog/v1", opts)(next)
		opts.Tags[0] = "other"
		ctx := t.Context()
		in := shnrq.Input{Method: "GET", Path: []byte("/books")}
		first := h(ctx, in)
		first.Body[0] = '0'
		if got := h(ctx, in); string(got.Body) != "1" {
			t.Fatal(got)
		}
		for _, change := range []func(*shnrq.Input){
			func(r *shnrq.Input) { r.Subject = "alice" },
			func(r *shnrq.Input) { r.NoCache = true },
			func(r *shnrq.Input) { r.Method = "POST" },
			func(r *shnrq.Input) { r.Method = "HEAD" },
			func(r *shnrq.Input) { r.Body = []byte("x") },
		} {
			r := in
			change(&r)
			before := calls
			h(ctx, r)
			h(ctx, r)
			if calls != before+2 {
				t.Fatal(r)
			}
		}
		for _, change := range []func(*shnrq.Input){
			func(r *shnrq.Input) { r.AcceptLanguage = "kk" },
			func(r *shnrq.Input) { r.Accept = "application/json" },
			func(r *shnrq.Input) { r.UserAgent = "another" },
			func(r *shnrq.Input) { r.Query = url.Values{"after": {"8"}} },
			func(r *shnrq.Input) { r.Path = []byte("/other") },
		} {
			r := in
			change(&r)
			before := calls
			h(ctx, r)
			h(ctx, r)
			if calls != before+1 {
				t.Fatal(r)
			}
		}
		if got := h(ctx, in); string(got.Body) != "1" {
			t.Fatal(got)
		}
		if err := c.Invalidate(ctx, "catalog"); err != nil {
			t.Fatal(err)
		}
		before := calls
		h(ctx, in)
		h(ctx, in)
		time.Sleep(time.Minute)
		h(ctx, in)
		cache.PublicJSON(c, "catalog/v2", opts)(next)(ctx, in)
		if calls != before+3 {
			t.Fatal(calls)
		}
	})
}

func TestPublicJSONConcurrent(t *testing.T) {
	page := jettmpl.MustCompile("{{.Number}}")
	for _, tc := range []struct {
		name  string
		reply shnrq.Reply
		want  int32
	}{
		{"shared", shnrq.JSON(200, 42), 1},
		{"html", page.Reply("42"), 8},
		{"large", shnrq.JSON(200, 420), 8},
		{"failure", shnrq.JSON(503, 42), 8},
		{"invalid", shnrq.Reply{Status: 200, Body: []byte("x")}, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				h := cache.PublicJSON(cache.NewMemory(1), "demo", cache.HTTPOptions{TTL: time.Minute, MaxBytes: 2})(func(context.Context, shnrq.Input) shnrq.Reply {
					calls.Add(1)
					time.Sleep(time.Second)
					return tc.reply
				})
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(func() {
						r := h(t.Context(), shnrq.Input{Method: "GET", Path: []byte("/")})
						if r.Status != tc.reply.Status || string(r.Body) != string(tc.reply.Body) || r.IsJSON() != tc.reply.IsJSON() {
							t.Error(r)
						}
					})
				}
				wg.Wait()
				if calls.Load() != tc.want {
					t.Fatal(calls.Load())
				}
			})
		})
	}
}
