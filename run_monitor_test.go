package shanraq

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"shanraq.com/config"
	"shanraq.com/observe"
)

func TestMonitoredHandler(t *testing.T) {
	m := observe.New(observe.Options{})
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.org"}}
	calls := 0
	h := monitoredHandler(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if observe.RequestID(r.Context()) == "" {
			t.Error("missing request ID")
		}
		w.WriteHeader(http.StatusAccepted)
	}), m)
	for _, host := range []string{"example.org", "other.example"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://"+host+"/", nil))
	}
	s := m.Snapshot()
	if calls != 1 || s.Requests != 2 || s.Status[2] != 1 || s.Status[4] != 1 || s.InFlight != 0 {
		t.Fatalf("calls=%d snapshot=%+v", calls, s)
	}
}
