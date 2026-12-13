package cache

import (
	"container/list"
	"context"
	"slices"
	"sync"
	"time"
)

type entry struct {
	key     string
	data    []byte
	expires time.Time
	tags    []string
}

type memory struct {
	mu     sync.Mutex
	now    func() time.Time
	limit  int
	items  map[string]*list.Element
	recent list.List
}

// NewMemory returns a least-recently-used cache bounded by entry count.
// A nonpositive limit is a configuration error and panics.
func NewMemory(limit int) *Cache {
	if limit <= 0 {
		panic("cache: positive capacity required")
	}
	return newCache(&memory{limit: limit, now: time.Now, items: make(map[string]*list.Element)})
}

func (m *memory) drop(el *list.Element) {
	delete(m.items, el.Value.(entry).key)
	m.recent.Remove(el)
}

func (m *memory) get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el := m.items[key]; el != nil {
		e := el.Value.(entry)
		if m.now().Before(e.expires) {
			m.recent.MoveToFront(el)
			return e.data, nil
		}
		m.drop(el)
	}
	return nil, nil
}

func (m *memory) put(_ context.Context, key string, data []byte, ttl time.Duration, tags []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el := m.items[key]; el != nil {
		m.drop(el)
	}
	if len(m.items) == m.limit {
		m.drop(m.recent.Back())
	}
	m.items[key] = m.recent.PushFront(entry{key, data, m.now().Add(ttl), slices.Clone(tags)})
	return nil
}

func (m *memory) remove(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el := m.items[key]; el != nil {
		m.drop(el)
	}
	return nil
}

func (m *memory) invalidate(_ context.Context, tags []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, el := range m.items {
		if matches(el.Value.(entry).tags, tags) {
			m.drop(el)
		}
	}
	return nil
}

func (m *memory) prune(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	before, now := len(m.items), m.now()
	for _, el := range m.items {
		if !now.Before(el.Value.(entry).expires) {
			m.drop(el)
		}
	}
	return int64(before - len(m.items)), nil
}
