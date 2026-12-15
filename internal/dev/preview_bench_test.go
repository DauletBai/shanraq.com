package dev

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Exercise the preview proxy over a real upstream socket. The browser
// side is in memory so it never opens a competing connection pool.
func BenchmarkPreviewJSON(b *testing.B) {
	const payload = `{"id":"42","available":true}`
	var opened atomic.Int64
	app := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, payload)
	}))
	app.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	app.Start()
	defer app.Close()
	p := new(preview)
	p.replace(1, &process{addr: app.Listener.Addr().String()}, "", "")
	defer p.replace(2, nil, "", "")
	req := httptest.NewRequest("GET", "http://localhost/api/items/42", nil)
	check := func() {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Body.String() != payload {
			b.Fatalf("unexpected response %d %q", rec.Code, rec.Body.String())
		}
	}
	check()
	opened.Store(0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		check()
	}
	b.StopTimer()
	b.ReportMetric(float64(opened.Load()), "new-conns")
}
