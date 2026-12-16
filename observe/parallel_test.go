package observe_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"shanraq.com/observe"
)

// BenchmarkParallelMonitor isolates accounting from routing and transport.
func BenchmarkParallelMonitor(b *testing.B) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	for _, tc := range []struct {
		name string
		wrap func(*observe.Monitor, http.Handler) http.Handler
	}{
		{"Measure", (*observe.Monitor).Measure}, {"HTTP", (*observe.Monitor).HTTP},
	} {
		b.Run(tc.name, func(b *testing.B) {
			handler := tc.wrap(observe.New(observe.Options{}), next)
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				r := httptest.NewRequest("GET", "/", nil)
				w := &sink{make(http.Header)}
				for pb.Next() {
					clear(w.header)
					handler.ServeHTTP(w, r)
				}
			})
		})
	}
}

func TestParallelAccounting(t *testing.T) {
	m := observe.New(observe.Options{})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			status := []int{200, 201, 404, 400}[i%4]
			h := m.Measure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("abc"))
			}))
			r := httptest.NewRequest("GET", "/", nil)
			w := &sink{make(http.Header)}
			for j := range 200 {
				h.ServeHTTP(w, r)
				if j%25 == 0 && m.Snapshot().InFlight < 0 {
					t.Error("negative in-flight gauge")
				}
			}
		})
	}
	wg.Wait()
	s := m.Snapshot()
	if s.InFlight != 0 || s.Requests != 3200 || s.Status[2] != 1600 || s.Status[4] != 1600 || s.Bytes != 9600 || s.DurationSeconds <= 0 {
		t.Fatalf("incorrect totals %+v", s)
	}
	w := httptest.NewRecorder()
	m.Metrics(w, nil)
	for _, line := range []string{
		`shanraq_http_request_duration_seconds_bucket{le="+Inf"} 3200`,
		"shanraq_http_request_duration_seconds_count 3200",
		"shanraq_http_response_bytes_total 9600",
	} {
		if !strings.Contains(w.Body.String(), line+"\n") {
			t.Errorf("missing %s", line)
		}
	}
}

func TestParallelRequestIDs(t *testing.T) {
	const workers, requests = 16, 128
	ids := make(chan string, workers*requests)
	h := observe.New(observe.Options{}).HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := observe.RequestID(r.Context())
		if id != w.Header().Get("X-Request-ID") || len(id) != 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			t.Errorf("unexpected ID %q", id)
		}
		ids <- id
	}))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Request-ID", "client-supplied")
			w := &sink{make(http.Header)}
			for range requests {
				clear(w.header)
				h.ServeHTTP(w, r)
			}
		})
	}
	wg.Wait()
	close(ids)
	seen := make(map[string]bool)
	for id := range ids {
		if seen[id] {
			t.Fatalf("reused request ID %q", id)
		}
		seen[id] = true
	}
	if len(seen) != workers*requests {
		t.Fatal(len(seen))
	}
}
