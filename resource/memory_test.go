package resource_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"shanraq.com/resource"
)

func TestMemoryListGaps(t *testing.T) {
	ctx := t.Context()
	m := resource.NewMemory(build)
	add := func(n int) {
		t.Helper()
		for range n {
			if _, err := m.Create(ctx, input{"row"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove := func(ids ...int64) {
		t.Helper()
		for _, id := range ids {
			if err := m.Delete(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(after int64, limit int, want ...int64) {
		t.Helper()
		rows, err := m.List(ctx, after, limit)
		if err != nil || rows == nil || len(rows) != len(want) {
			t.Fatalf("after %d limit %d: %v, %v", after, limit, rows, err)
		}
		for i, row := range rows {
			if row.ID != want[i] {
				t.Fatalf("after %d: %v, want %v", after, rows, want)
			}
			rows[i] = record{}
		}
	}
	check(0, 3)
	add(8)
	remove(1, 4, 7)
	check(-1, 3, 2, 3, 5)
	check(4, 2, 5, 6)
	check(3, math.MaxInt, 5, 6, 8)
	check(0, -1)
	check(math.MaxInt64, 10)
	remove(2)
	check(2, 4, 3, 5, 6, 8)
	check(4, 2, 5, 6)
	if _, err := m.Update(ctx, 5, input{"changed"}); err != nil {
		t.Fatal(err)
	}
	rows, err := m.List(ctx, 3, 1)
	if err != nil || !slices.Equal(rows, []record{{5, "changed"}}) {
		t.Fatal(rows, err)
	}
	remove(3, 5, 6, 8)
	check(0, 1)
	add(1)
	check(8, 1, 9)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.List(cancelled, 0, 10); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func BenchmarkMemoryList(b *testing.B) {
	m := resource.NewMemory(build)
	ctx := b.Context()
	for range 10000 {
		if _, err := m.Create(ctx, input{"row"}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		rows, err := m.List(ctx, 8000, 20)
		if err != nil || len(rows) != 20 || rows[0].ID != 8001 {
			b.Fatal(rows, err)
		}
	}
}
