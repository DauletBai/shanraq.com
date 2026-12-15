package resource_test

import (
	"testing"

	"shanraq.com/resource"
)

// BenchmarkParallelList also measures invalidation cost on a busy store.
func BenchmarkParallelList(b *testing.B) {
	for _, tc := range []struct {
		name  string
		every int
	}{{"Read", 0}, {"Mixed", 16}, {"Churn", 2}} {
		b.Run(tc.name, func(b *testing.B) {
			m := resource.NewMemory(build)
			ctx := b.Context()
			for range 20 {
				if _, err := m.Create(ctx, input{"tea"}); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0
				for pb.Next() {
					i++
					if tc.every != 0 && i%tc.every == 0 {
						if _, err := m.Update(ctx, 1, input{"mint"}); err != nil {
							b.Error(err)
							return
						}
						continue
					}
					rows, err := m.List(ctx, 0, 50)
					if err != nil || len(rows) != 20 || rows[0].ID != 1 || rows[19].ID != 20 {
						b.Error("invalid page")
						return
					}
				}
			})
		})
	}
}
