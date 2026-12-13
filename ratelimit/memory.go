package ratelimit

import (
	"container/heap"
	"context"
	"sync"
	"time"
)

// NewMemory bounds the number of tracked identities across all policies.
// A new identity receives ErrCapacity if no slot can be reclaimed.
func NewMemory(maxKeys int) *Limiter {
	if maxKeys < 1 {
		panic("ratelimit: positive memory capacity required")
	}
	return &Limiter{&memory{limit: maxKeys, items: make(map[[32]byte]*bucket)}}
}

type memory struct {
	mu     sync.Mutex
	limit  int
	items  map[[32]byte]*bucket
	expiry deadlines
}

type bucket struct {
	key   [32]byte
	full  time.Time
	index int
}

// Keep exactly one heap node per key, including under repeated requests.
type deadlines []*bucket

func (d deadlines) Len() int           { return len(d) }
func (d deadlines) Less(i, j int) bool { return d[i].full.Before(d[j].full) }
func (d deadlines) Swap(i, j int) {
	d[i], d[j] = d[j], d[i]
	d[i].index = i
	d[j].index = j
}
func (d *deadlines) Push(x any) {
	b := x.(*bucket)
	b.index = len(*d)
	*d = append(*d, b)
}
func (d *deadlines) Pop() any {
	i := len(*d) - 1
	b := (*d)[i]
	(*d)[i] = nil
	*d = (*d)[:i]
	return b
}

func (m *memory) take(ctx context.Context, key [32]byte, p Policy) (bool, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	now := time.Now()
	b := m.items[key]
	if b == nil {
		if len(m.items) == m.limit {
			if m.expiry[0].full.After(now) {
				return false, 0, ErrCapacity
			}
			m.dropFirst()
		}
		b = &bucket{key: key, full: now.Add(p.Every)}
		m.items[key] = b
		heap.Push(&m.expiry, b)
		return true, p.Every, nil
	}
	debt := max(0, b.full.Sub(now))
	if debt > time.Duration(p.Burst-1)*p.Every {
		return false, debt, nil
	}
	debt += p.Every
	b.full = now.Add(debt)
	heap.Fix(&m.expiry, b.index)
	return true, debt, nil
}

func (m *memory) dropFirst() { delete(m.items, heap.Pop(&m.expiry).(*bucket).key) }

func (m *memory) prune(ctx context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var n int64
	for len(m.expiry) > 0 && !m.expiry[0].full.After(now) {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		m.dropFirst()
		n++
	}
	return n, nil
}
