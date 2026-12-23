package benchhtml

import (
	"slices"
	"testing"
	"time"
)

func TestSplitSamples(t *testing.T) {
	for _, tc := range []struct {
		requests, workers int
		starts            []time.Duration
	}{
		{1, 1, []time.Duration{0}},
		{3, 3, []time.Duration{0, 1, 2}},
		{1000, 1, []time.Duration{0}},
		{3002, 3, []time.Duration{0, 1000, 2000, 2001, 3001}},
	} {
		samples := make([]time.Duration, tc.requests)
		for i := range samples {
			samples[i] = time.Duration(i)
		}
		opened, reused := splitSamples(samples, tc.workers)
		if !slices.Equal(opened, tc.starts) || len(reused) != tc.requests-len(tc.starts) {
			t.Fatalf("%d requests, %d workers: opens %v, reused %d", tc.requests, tc.workers, opened, len(reused))
		}
		slices.Sort(samples)
		for i, sample := range samples {
			if sample != time.Duration(i) {
				t.Fatalf("sample %d lost or duplicated", i)
			}
		}
	}
	opened, reused := splitSamples(make([]time.Duration, 131072), 64)
	if len(opened) != 192 || len(reused) != 130880 {
		t.Fatalf("64 clients: %d opens, %d reused", len(opened), len(reused))
	}
}
