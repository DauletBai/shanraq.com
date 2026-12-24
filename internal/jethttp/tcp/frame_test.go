package tcp

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// Replay different responses on one connection. Compare the full wire
// bytes to an encoder with no history, including after a pipeline write.
func TestFrameReuse(t *testing.T) {
	const policy = "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\n"
	now := time.Unix(123456, 0)
	a := Reply{Status: 200, ID: strings.Repeat("A", 26), Body: []byte("123")}
	b := Reply{Status: 200, ID: strings.Repeat("B", 26), Body: []byte(`"a longer string"`)}
	var f encoder
	check := func(r Reply, p string, head bool) {
		t.Helper()
		got := f.encodeAt(r, p, head, now)
		want := new(encoder).encodeAt(r, p, head, now)
		if len(got) == 0 || !bytes.Equal(got, want) {
			t.Fatalf("wire mismatch: %q want %q", got, want)
		}
		f.afterWrite()
	}
	for _, status := range []int{200, 201} {
		a.Status, b.Status = status, status
		check(a, policy, false)
		check(b, policy, true)
		check(a, policy, false)
		bad := b
		bad.ID = strings.Repeat("\n", 26)
		if f.encodeAt(bad, policy, false, now) != nil {
			t.Fatal("accepted invalid id")
		}
		check(b, policy, false)
		check(a, policy+"Connection: close\r\n", false)
		check(b, policy, false)
		check(Reply{Status: 200, media: pageHTML, ID: a.ID, Body: []byte("html")}, policy, false)
		check(a, policy, false)
		check(Reply{Status: 503, RetryAfterSeconds: 3, ID: b.ID, Body: b.Body}, policy, false)
		check(a, policy, false)
		check(Reply{Status: 204, ID: b.ID}, policy, false)
		check(a, policy, false)
		first := new(encoder).encodeAt(a, policy, false, now)
		now = now.Add(time.Second)
		second := new(encoder).encodeAt(b, policy, true, now)
		if !bytes.Equal(f.appendAt(b, policy, true, now), append(first, second...)) {
			t.Fatal("pipeline changed across second boundary")
		}
		check(b, policy, false)
		now = now.Add(time.Second)
		check(a, policy, false)
		big := a
		big.Body = bytes.Repeat([]byte("3"), 32<<10)
		check(big, policy, false)
		for range 130 {
			check(b, policy, false)
		}
	}
}

func BenchmarkFrameJSON(b *testing.B) {
	const policy = "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\n"
	now := time.Unix(123456, 0)
	r := Reply{Status: 200, ID: strings.Repeat("A", 26), Body: []byte(`{"id":42,"name":"book","stock":5}`)}
	for _, mixed := range []bool{false, true} {
		name := "SameStatus"
		if mixed {
			name = "AlternatingStatus"
		}
		b.Run(name, func(b *testing.B) {
			var f encoder
			b.ReportAllocs()
			for b.Loop() {
				if mixed {
					r.Status = 401 - r.Status
				}
				if f.encodeAt(r, policy, false, now) == nil {
					b.Fatal("invalid frame")
				}
			}
		})
	}
}
