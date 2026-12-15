package resource

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPrefixLifetime(t *testing.T) {
	m := NewMemory(func(_ int64, v int) int { return v })
	ctx := t.Context()
	page := func(after int64, limit int, want ...int) {
		t.Helper()
		rows, err := m.List(ctx, after, limit)
		if err != nil || !slices.Equal(rows, want) || cap(rows) != len(rows) {
			t.Fatalf("List(%d, %d) = %v, %v, want %v", after, limit, rows, err, want)
		}
		if len(rows) > 0 {
			rows[0] = -1
		}
	}
	for _, v := range []int{1, 2, 3} {
		if _, err := m.Create(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		page(0, MaxPageSize+2, 1, 2, 3)
		page(1, 1, 2)
	}
	page(0, 1, 1)
	if m.front.Load() != nil {
		t.Fatal("cached a one-off or ineligible read")
	}
	page(0, 1, 1)
	page(0, 2, 1, 2)
	page(0, MaxPageSize+1, 1, 2, 3)
	if p := m.front.Load(); p == nil || len(p.rows) != 3 {
		t.Fatal("prefix did not expand")
	}
	page(0, 1, 1)
	page(0, 50, 1, 2, 3)
	page(0, 0)
	page(1, 1, 2)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if rows, err := m.List(canceled, 0, 2); err != context.Canceled || rows != nil {
		t.Fatal("cache ignored cancellation")
	}
	if _, err := m.Create(ctx, 4); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		page(0, 5, 1, 2, 3, 4)
	}
	if _, err := m.Update(ctx, 2, 8); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		page(0, 3, 1, 8, 3)
	}
	for id := int64(1); id <= 4; id++ {
		if err := m.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
		if m.front.Load() != nil {
			t.Fatal("stale prefix after delete")
		}
		for range 3 {
			page(0, 3, []int{1, 8, 3, 4}[id:]...)
		}
	}
}

func TestConcurrentPrefixVisibility(t *testing.T) {
	m := NewMemory(func(_ int64, v int64) int64 { return v })
	ctx := t.Context()
	if _, err := m.Create(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var committed atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				floor := committed.Load()
				rows, err := m.List(ctx, 0, 1)
				if err != nil || len(rows) != 1 || rows[0] < floor {
					t.Errorf("read %v, %v after version %d", rows, err, floor)
					return
				}
			}
		})
	}
	for v := int64(1); v <= 250; v++ {
		if _, err := m.Update(ctx, 1, v); err != nil {
			t.Error(err)
			break
		}
		committed.Store(v)
	}
	wg.Wait()
}
