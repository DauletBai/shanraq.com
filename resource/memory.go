package resource

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
)

// Memory is a process-local store for immutable values. The zero value is not ready for use.
type Memory[T, Input any] struct {
	mu    sync.RWMutex
	next  int64
	rows  map[int64]T
	ids   []int64 // Ascending creation order. Deleted IDs are skipped until compaction.
	build func(int64, Input) T
	front atomic.Pointer[prefix[T]]
	seen  atomic.Bool
}

// A prefix contains only immutable rows, never a caller's result slice.
// Store the total so short collections can satisfy a larger requested limit.
type prefix[T any] struct {
	rows  []T
	total int
}

// Writers hold the exclusive lock. A concurrent hit can finish against the
// previous snapshot, but no reader can publish it after invalidation.
func (m *Memory[T, Input]) invalidate() {
	if m.seen.Load() {
		m.seen.Store(false)
		m.front.Store(nil)
	}
}

// NewMemory expects a pure constructor that sets the ID and copies writable fields.
func NewMemory[T, Input any](build func(int64, Input) T) *Memory[T, Input] {
	return &Memory[T, Input]{rows: make(map[int64]T), build: build}
}

func (m *Memory[T, Input]) List(ctx context.Context, after int64, limit int) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Bypass the shared reader count only for bounded, repeated first pages.
	eligible := after == 0 && limit > 0 && limit <= MaxPageSize+1
	if eligible {
		if page := m.front.Load(); page != nil && (limit <= len(page.rows) || len(page.rows) == page.total) {
			rows := slices.Clone(page.rows[:min(len(page.rows), limit)])
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return rows[:len(rows):len(rows)], nil
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := m.ids
	if after > 0 {
		i, found := slices.BinarySearch(ids, after)
		if found {
			i++
		}
		ids = ids[i:]
	}
	size := min(len(ids), len(m.rows), max(limit, 0))
	rows := make([]T, 0, size)
	for _, id := range ids {
		if len(rows) == size {
			break
		}
		if row, ok := m.rows[id]; ok {
			rows = append(rows, row)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Skip one-off reads between writes. Publish under the read lock so a
	// write cannot invalidate a snapshot while it is being constructed.
	if eligible && len(rows) > 0 && m.seen.Swap(true) {
		old := m.front.Load()
		if old == nil || len(rows) > len(old.rows) {
			m.front.CompareAndSwap(old, &prefix[T]{slices.Clone(rows), len(m.rows)})
		}
	}
	return rows[:len(rows):len(rows)], nil
}

func (m *Memory[T, Input]) Get(ctx context.Context, id int64) (T, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		var empty T
		return empty, err
	}
	v, ok := m.rows[id]
	if !ok {
		return v, ErrNotFound
	}
	return v, nil
}

func (m *Memory[T, Input]) Create(ctx context.Context, in Input) (T, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		var empty T
		return empty, err
	}
	m.next++
	v := m.build(m.next, in)
	m.rows[m.next] = v
	m.ids = append(m.ids, m.next)
	m.invalidate()
	return v, nil
}

func (m *Memory[T, Input]) Update(ctx context.Context, id int64, in Input) (T, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var empty T
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if _, ok := m.rows[id]; !ok {
		return empty, ErrNotFound
	}
	v := m.build(id, in)
	m.rows[id] = v
	m.invalidate()
	return v, nil
}

func (m *Memory[T, Input]) Delete(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := m.rows[id]; !ok {
		return ErrNotFound
	}
	delete(m.rows, id)
	m.invalidate()
	// Rebuild only after at least half the index has been deleted. This
	// bounds gaps under churn without shifting the tail for every delete.
	if len(m.rows) == 0 {
		m.ids = nil
	} else if len(m.rows) <= len(m.ids)/2 {
		live := make([]int64, 0, len(m.rows))
		for _, key := range m.ids {
			if _, ok := m.rows[key]; ok {
				live = append(live, key)
			}
		}
		m.ids = live
	}
	return nil
}

// Snapshot copies the immutable rows under one read lock. In-memory search
// can then filter and sort without holding up writers.
func (m *Memory[T, Input]) Snapshot(ctx context.Context) ([]T, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows := make([]T, 0, len(m.rows))
	for _, row := range m.rows {
		rows = append(rows, row)
	}
	return rows, nil
}
