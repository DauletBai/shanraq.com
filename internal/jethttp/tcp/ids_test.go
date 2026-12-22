package tcp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRequestIDs(t *testing.T) {
	var ids requestIDs
	seen := map[string]bool{}
	var frame encoder
	for i := 0; i < 1+8+4096; i++ {
		id := ids.next()
		if i == 0 && ids.remaining != "" || i == 1 && len(ids.remaining) != 7*26 || i == 9 && len(ids.remaining) != 15*26 {
			t.Fatalf("unexpected ID reserve after request %d: %d bytes", i+1, len(ids.remaining))
		}
		if len(id) != 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || seen[id] {
			t.Fatalf("bad ID at request %d", i)
		}
		seen[id] = true
		if frame.encodeAt(Reply{Status: 204, ID: id}, "", false, time.Now()) == nil {
			t.Fatal("generated ID rejected")
		}
	}
	if len(ids.remaining) != 0 {
		t.Fatal("unexpected batch size")
	}
	for i := range 256 {
		id := strings.Repeat("A", 25) + string([]byte{byte(i)})
		valid := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567", byte(i)) >= 0
		if (frame.encodeAt(Reply{Status: 204, ID: id}, "", false, time.Now()) != nil) != valid {
			t.Fatalf("invalid ID classification for %d", i)
		}
	}
}

func TestGroupedLifetime(t *testing.T) {
	type key struct{}
	parent, stop := context.WithCancelCause(context.WithValue(context.Background(), key{}, "shared"))
	defer stop(nil)
	ids := requestIDs{parent: parent}
	for range 9 {
		ids.next()
		if ids.group != nil {
			t.Fatal("group allocated on a short connection")
		}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 3 * batchIDs {
		id := ids.next()
		c := ids.scope(time.Minute)
		if RequestID(c) != id || c.state.Load() != nil {
			t.Fatal("incorrect ID or premature observation")
		}
		if i%2 == 0 {
			_ = c.Done()
		}
		wg.Go(func() {
			<-start
			child, cancel := context.WithCancel(c)
			defer cancel()
			select {
			case <-child.Done():
			case <-time.After(time.Second):
				t.Error("child still active")
			}
			if RequestID(child) != id || RequestID(context.WithoutCancel(c)) != id || c.Value(key{}) != "shared" || context.Cause(c) != context.Canceled {
				t.Error("retained context changed")
			}
		})
		c.finish()
	}
	close(start)
	for range 4 * batchIDs {
		ids.next()
	}
	wg.Wait()
	ids.next()
	expired := ids.scope(-time.Second)
	ids.next()
	active := ids.scope(time.Minute)
	expired.finish()
	if active.group != expired.group || expired.Err() != context.DeadlineExceeded || active.Err() != nil {
		t.Fatal("shared deadline or cancellation")
	}
	cause := errors.New("shutdown")
	stop(cause)
	active.finish()
	if context.Cause(active) != cause || context.Cause(expired) != context.DeadlineExceeded {
		t.Fatal("cause changed")
	}
}

func TestGroupHonorsParentDeadline(t *testing.T) {
	deadline := time.Now().Add(-time.Second)
	cause := errors.New("connection expired")
	parent, stop := context.WithDeadlineCause(context.Background(), deadline, cause)
	defer stop()
	ids := requestIDs{parent: parent}
	for range 10 {
		ids.next()
	}
	c := ids.scope(time.Minute)
	defer c.finish()
	if d, ok := c.Deadline(); !ok || d != deadline || c.Err() != context.DeadlineExceeded || context.Cause(c) != cause {
		t.Fatal("group lost earlier parent deadline or cause")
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
	if allocs > batchIDs+2 {
		t.Fatalf("unexpected %.2f allocations per block", allocs)
	}
}
