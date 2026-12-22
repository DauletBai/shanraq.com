//go:build go1.28

package observe

import (
	"sync"
	"testing"
)

// BenchmarkMetricUpdates models the four cumulative updates for a small
// successful request. Each worker represents a persistent native connection.
// The in-flight gauge, request IDs and admission checks are not accumulators
// and are deliberately outside both loops.
func BenchmarkMetricUpdates(b *testing.B) {
	const size, nanos = 256, 50_000
	check := func(b *testing.B, status, bin, bytes, duration uint64) {
		b.Helper()
		n := uint64(b.N)
		if status != n || bin != n || bytes != n*size || duration != n*nanos {
			b.Fatalf("wrong totals after %d updates: %d %d %d %d", n, status, bin, bytes, duration)
		}
	}
	b.Run("StreamShards", func(b *testing.B) {
		m := New(Options{})
		b.SetParallelism(8)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			c := m.shard(int((m.next.Add(1) - 1) % uint32(len(m.extra)+1)))
			for pb.Next() {
				c.statuses[2].Add(1)
				c.bins[0].Add(1)
				c.nanos.Add(nanos)
				c.bytes.Add(size)
			}
		})
		b.StopTimer()
		var status, bin, bytes, duration uint64
		for i := 0; i <= len(m.extra); i++ {
			c := m.shard(i)
			status += c.statuses[2].Load()
			bin += c.bins[0].Load()
			bytes += c.bytes.Load()
			duration += c.nanos.Load()
		}
		check(b, status, bin, bytes, duration)
	})
	b.Run("SyncCounter", func(b *testing.B) {
		var status, bin, bytes, duration sync.Counter[uint64]
		b.SetParallelism(8)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				status.Add(1)
				bin.Add(1)
				duration.Add(nanos)
				bytes.Add(size)
			}
		})
		b.StopTimer()
		check(b, status.Value(), bin.Value(), bytes.Value(), duration.Value())
	})
}
