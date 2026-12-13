package observe_test

import (
	"database/sql"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"shanraq.com/observe"
)

func TestPoolMetrics(t *testing.T) {
	db := new(sql.DB)
	db.SetMaxOpenConns(7)
	h := observe.PoolMetrics(db)
	for _, limit := range []int{7, 3} {
		db.SetMaxOpenConns(limit)
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/metrics/db", nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Type"), "version=0.0.4") {
			t.Fatal(w)
		}
		for _, want := range []string{
			"shanraq_db_max_open_connections " + strconv.Itoa(limit),
			"shanraq_db_open_connections 0",
			"shanraq_db_wait_seconds_total 0",
			`shanraq_db_closed_total{reason="idle_limit"} 0`,
		} {
			if !strings.Contains(w.Body.String(), want+"\n") {
				t.Fatal(w.Body.String())
			}
		}
	}
}
