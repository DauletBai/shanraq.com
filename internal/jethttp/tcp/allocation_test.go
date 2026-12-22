//go:build !race

package tcp

import (
	"context"
	"testing"
	"time"
)

// Measure heap traffic on a normal build. The race detector instruments
// synchronization and can change allocation counts on some platforms.
// The lifetime, cancellation and ID tests still run under -race.
func TestPollingAllocationBudget(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	allocs := testing.AllocsPerRun(1000, func() {
		ctx := newPollingContext(parent, "req", time.Minute)
		defer ctx.finish()
		if RequestID(ctx) != "req" || ctx.Err() != nil || ctx.state.Load() != nil {
			t.Fatal("expected live polling request")
		}
	})
	if allocs > 1 {
		t.Fatalf("synchronous request scope used %.2f allocations, want at most one", allocs)
	}
}

func TestGroupedPollingAllocationBudget(t *testing.T) {
	ids := requestIDs{parent: context.Background()}
	for range 9 {
		ids.next()
	}
	allocs := testing.AllocsPerRun(100, func() {
		for range batchIDs {
			id := ids.next()
			c := ids.scope(time.Minute)
			if c.Err() != nil || RequestID(c) != id {
				t.Fatal("scope")
			}
			c.finish()
			if c.state.Load() != finishedScope {
				t.Fatal("unexpected observer")
			}
		}
	})
	// One context per request, one group and one immutable ID block.
	t.Logf("%.2f allocations per block of %d requests", allocs, batchIDs)
	if allocs > batchIDs+2 {
		t.Fatalf("unexpected %.2f allocations per block", allocs)
	}
}
