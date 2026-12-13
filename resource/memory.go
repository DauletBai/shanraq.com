package resource

import (
	"context"
	"slices"
	"sync"
)

// Memory is a process-local store for immutable values. The zero value is not ready for use.
type Memory[T, Input any] struct {
	mu    sync.RWMutex
	next  int64
	rows  map[int64]T
	build func(int64, Input) T
}

// NewMemory expects a pure constructor that sets the ID and copies writable fields.
func NewMemory[T, Input any](build func(int64, Input) T) *Memory[T, Input] {
	return &Memory[T, Input]{rows: make(map[int64]T), build: build}
}

func (m *Memory[T, Input]) List(ctx context.Context, after int64, limit int) ([]T, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(m.rows))
	for id := range m.rows {
		if id > after {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	rows := make([]T, min(len(ids), max(limit, 0)))
	for i, id := range ids[:len(rows)] {
		rows[i] = m.rows[id]
	}
	return rows, nil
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
