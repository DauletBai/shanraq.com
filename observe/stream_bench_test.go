package observe

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"shanraq.com/internal/webpolicy"
)

// Keep the counter assignment fixed for the lifetime of each simulated
// connection. Include the gauge and every cumulative update in both arms.
func BenchmarkStreamAccounting(b *testing.B) {
	procs := runtime.GOMAXPROCS(0)
	for _, streams := range []int{1, 64, 256} {
		for _, factor := range []int{1, 2, 4, 8} {
			shards := min(32, procs*factor)
			b.Run(fmt.Sprintf("streams=%d/shards=%d", streams*procs, shards), func(b *testing.B) {
				m := &Monitor{extra: make([]counters, shards-1)}
				b.SetParallelism(streams)
				b.ReportAllocs()
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					c := m.stream(&webpolicy.TransportRequest{}).count
					for pb.Next() {
						c.active.Add(1)
						c.record(200, 256, 50*time.Microsecond, false, false)
					}
				})
				b.StopTimer()
				s := m.Snapshot()
				if s.InFlight != 0 || s.Requests != uint64(b.N) || s.Status[2] != s.Requests || s.Bytes != s.Requests*256 {
					b.Fatal("inconsistent accounting", s)
				}
			})
		}
	}
}
