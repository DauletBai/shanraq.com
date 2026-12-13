package observe

import (
	"database/sql"
	"fmt"
	"net/http"
)

// PoolMetrics exposes one database/sql pool on an administration mux.
// A scrape only reads DB.Stats. It never acquires a database connection.
func PoolMetrics(db *sql.DB) http.HandlerFunc {
	if db == nil {
		panic("observe: nil database pool")
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		s := db.Stats()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `# TYPE shanraq_db_max_open_connections gauge
shanraq_db_max_open_connections %d
# TYPE shanraq_db_open_connections gauge
shanraq_db_open_connections %d
# TYPE shanraq_db_in_use_connections gauge
shanraq_db_in_use_connections %d
# TYPE shanraq_db_idle_connections gauge
shanraq_db_idle_connections %d
# TYPE shanraq_db_waits_total counter
shanraq_db_waits_total %d
# TYPE shanraq_db_wait_seconds_total counter
shanraq_db_wait_seconds_total %g
# TYPE shanraq_db_closed_total counter
shanraq_db_closed_total{reason="idle_limit"} %d
shanraq_db_closed_total{reason="idle_time"} %d
shanraq_db_closed_total{reason="lifetime"} %d
`, s.MaxOpenConnections, s.OpenConnections, s.InUse, s.Idle, s.WaitCount,
			s.WaitDuration.Seconds(), s.MaxIdleClosed, s.MaxIdleTimeClosed, s.MaxLifetimeClosed)
	}
}
