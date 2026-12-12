package auth

import (
	"context"
	"sync"
	"time"
)

type account struct {
	Username, Hash string
	Access
	Revision int64
	Disabled bool
}

type session struct {
	Username           string
	Revision           int64
	Expires, IdleUntil time.Time
}

// SessionStore is provided by NewMemoryStore or NewPostgresStore.
// Account updates invalidate sessions and reject stale password checks.
type SessionStore interface {
	create(context.Context, account) error
	load(context.Context, string) (account, error)
	replace(context.Context, account) error
	start(context.Context, [32]byte, [32]byte, session) error
	resume(context.Context, [32]byte, time.Time, time.Time) (account, error)
	revoke(context.Context, [32]byte) error
	prune(context.Context, time.Time) (int64, error)
}

type memoryStore struct {
	mu       sync.Mutex
	accounts map[string]account
	sessions map[[32]byte]session
}

// NewMemoryStore keeps users and sessions in one process for tests and development.
func NewMemoryStore() SessionStore {
	return &memoryStore{accounts: make(map[string]account), sessions: make(map[[32]byte]session)}
}

func (m *memoryStore) create(_ context.Context, a account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.accounts[a.Username]; ok {
		return ErrUserExists
	}
	m.accounts[a.Username] = a
	return nil
}

func (m *memoryStore) load(_ context.Context, name string) (account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[name]
	if !ok {
		return account{}, ErrInvalid
	}
	return a, nil
}

func (m *memoryStore) replace(_ context.Context, a account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accounts[a.Username].Revision != a.Revision {
		return ErrConflict
	}
	a.Revision++
	m.accounts[a.Username] = a
	for k, v := range m.sessions {
		if v.Username == a.Username {
			delete(m.sessions, k)
		}
	}
	return nil
}

func (m *memoryStore) start(_ context.Context, key, previous [32]byte, v session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[v.Username]
	if !ok || a.Disabled || a.Revision != v.Revision {
		return ErrInvalid
	}
	delete(m.sessions, previous)
	m.sessions[key] = v
	return nil
}

func (m *memoryStore) resume(_ context.Context, key [32]byte, now, until time.Time) (account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.sessions[key]
	a := m.accounts[v.Username]
	if !ok || a.Disabled || a.Revision != v.Revision || !v.IdleUntil.After(now) || !v.Expires.After(now) {
		delete(m.sessions, key)
		return account{}, ErrInvalid
	}
	if until.After(v.IdleUntil) {
		v.IdleUntil = minTime(until, v.Expires)
		m.sessions[key] = v
	}
	a.Hash = ""
	return a, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (m *memoryStore) revoke(_ context.Context, key [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, key)
	return nil
}

func (m *memoryStore) prune(_ context.Context, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for k, v := range m.sessions {
		if !v.IdleUntil.After(now) {
			delete(m.sessions, k)
			n++
		}
	}
	return n, nil
}
