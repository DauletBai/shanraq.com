package ratelimit_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/ratelimit"
)

func TestBySubject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limit := ratelimit.NewMemory(2).BySubject(ratelimit.Policy{Name: "api", Every: 2500 * time.Millisecond, Burst: 1})
		calls := 0
		h := limit(func(context.Context, shnrq.Input) shnrq.Reply { calls++; return shnrq.JSON(200, true) })
		call := func(s string, status int, retry uint32) {
			t.Helper()
			r := h(t.Context(), shnrq.Input{Subject: s})
			if r.Status != status || r.RetryAfterSeconds != retry {
				t.Fatal(s, r)
			}
		}
		call("", 403, 0)
		call("one", 200, 0)
		call("one", 429, 3)
		call("two", 200, 0)
		call("three", 503, 0)
		time.Sleep(2500 * time.Millisecond)
		call("one", 200, 0)
		if calls != 3 {
			t.Fatal(calls)
		}
	})
}
