package jethttp_test

import (
	"context"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

// Measure the admission path without request parsing, sockets or a database.
// All variants run the same action and must complete every invocation.
func BenchmarkAdaptiveAdmission(b *testing.B) {
	for _, tc := range []struct {
		name string
		min  int
	}{{"bare", 0}, {"fixed", 16}, {"adaptive", 2}, {"wait", 2}, {"predict", 2}} {
		b.Run(tc.name, func(b *testing.B) {
			var h jethttp.Action = func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.Reply{Status: 204} }
			var gate *jethttp.AdaptiveLimit
			if tc.min > 0 {
				var err error
				const target, wait = 10 * time.Millisecond, 3 * time.Millisecond
				switch tc.name {
				case "wait":
					gate, err = jethttp.NewAdaptiveLimitWithWait(tc.min, 16, target, 4, wait)
				case "predict":
					gate, err = jethttp.NewPredictiveLimit(tc.min, 16, target, 4, wait)
				default:
					gate, err = jethttp.NewAdaptiveLimit(tc.min, 16, target)
				}
				if err != nil {
					b.Fatal(err)
				}
				h = gate.Middleware(h)
			}
			ctx := b.Context()
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if h(ctx, jethttp.Input{}).Status != 204 {
						b.Error("unexpected refusal")
						return
					}
				}
			})
			b.StopTimer()
			if gate != nil {
				if s := gate.Stats(); s.Active != 0 || s.Rejected != 0 || s.Admitted != uint64(b.N) {
					b.Fatal(s)
				}
			}
		})
	}
}
