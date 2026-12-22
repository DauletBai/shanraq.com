package readhttp

import (
	"testing"

	"shanraq.com/internal/respond"
)

// Measure the components independently. The index alone is a lower bound:
// only the real ServeMux can resolve additional host and HEAD overrides.
func BenchmarkNativeStages(b *testing.B) {
	h := learned(b)
	_, mux := monitoredLookup()
	router := respond.LookupMux{ServeMux: mux}
	inputs := [2][]byte{[]byte("GET /items/42 HTTP/1.1\r\n" + publicHeaders), []byte("GET /items/73 HTTP/1.1\r\n" + publicHeaders)}
	keys := [2]string{"42", "73"}
	var pair [2]requestMatch
	for i, p := range inputs {
		m, n := h.scan(p)
		if n != len(p) {
			b.Fatal("uncached headers")
		}
		pair[i] = m
	}
	b.Run("Scan", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			p := inputs[i&1]
			m, n := h.scan(p)
			if n != len(p) || m.pathEnd != len("/items/42") {
				b.Fatal("missed path")
			}
		}
	})
	b.Run("Request", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r := h.request(pair[i&1])
			if r.URL.Path[len("/items/"):] != keys[i&1] {
				b.Fatal("wrong path")
			}
			h.release(r)
		}
	})
	r0, r1 := h.request(pair[0]), h.request(pair[1])
	var index respond.LookupIndex
	winner := router.Match(r0)
	if winner.Route == nil {
		b.Fatal("missing route")
	}
	index.Add(winner.Route)
	b.Run("ServeMuxMatch", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			r := r0
			if i&1 != 0 {
				r = r1
			}
			m := router.Match(r)
			if m.Route != winner.Route || m.Value != keys[i&1] {
				b.Fatal("wrong match")
			}
		}
	})
	b.Run("TypedIndexOnly", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			route, value := respond.FindLookup(&index, pair[i&1].target)
			if route != winner.Route || value != keys[i&1] {
				b.Fatal("wrong index match")
			}
		}
	})
}
