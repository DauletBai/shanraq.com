package auth

import (
	"context"
	"crypto/rand"
	"slices"
	"sync"
	"time"
)

type account struct {
	Username, Hash string
	Access
	Revision                  int64
	Disabled                  bool
	Email, Factor, RescueHash string
	Step                      int64
}

type session struct {
	Username           string
	Revision           int64
	Expires, IdleUntil time.Time
	Device
}

// SessionStore is provided by NewMemoryStore or NewPostgresStore.
// Account updates invalidate sessions and reject stale password checks.
type SessionStore interface {
	create(context.Context, account) error
	load(context.Context, string) (account, error)
	replace(context.Context, account) error
	start(context.Context, [32]byte, [32]byte, session) error
	inspect(context.Context, [32]byte, time.Time) (account, error)
	resume(context.Context, [32]byte, time.Time, time.Time) (account, error)
	revoke(context.Context, [32]byte) (string, error)
	consume(context.Context, account, int64) error
	devices(context.Context, string, [32]byte, time.Time) ([]Device, error)
	disconnect(context.Context, string, string, [32]byte) error
	appendEvent(context.Context, string, Event) error
	events(context.Context, string) ([]Event, error)
	purgeEvents(context.Context, time.Time) (int64, error)
	prune(context.Context, time.Time) (int64, error)
}

type memoryStore struct {
	mu       sync.Mutex
	accounts map[string]account
	sessions map[[32]byte]session
	history  map[string][]Event
}

// NewMemoryStore keeps users and sessions in one process for tests and development.
func NewMemoryStore() SessionStore {
	return &memoryStore{accounts: make(map[string]account), sessions: make(map[[32]byte]session), history: make(map[string][]Event)}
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
	if old := m.accounts[a.Username]; old.Factor == a.Factor {
		a.Step = max(a.Step, old.Step)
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
	v.ID = rand.Text()
	m.sessions[key] = v
	return nil
}

func (m *memoryStore) inspect(ctx context.Context, key [32]byte, now time.Time) (account, error) {
	return m.resume(ctx, key, now, time.Time{})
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
	if !until.IsZero() && now.After(v.LastSeen) {
		v.LastSeen = now
	}
	if until.After(v.IdleUntil) {
		v.IdleUntil = minTime(until, v.Expires)
	}
	m.sessions[key] = v
	a.Hash, a.Factor, a.RescueHash, a.Email = "", "", "", ""
	return a, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (m *memoryStore) revoke(_ context.Context, key [32]byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	name := m.sessions[key].Username
	delete(m.sessions, key)
	return name, nil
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

func (m *memoryStore) consume(_ context.Context, a account, step int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.accounts[a.Username]
	if current.Disabled || current.Revision != a.Revision || current.Factor == "" || current.Step >= step {
		return ErrInvalid
	}
	current.Step = step
	m.accounts[a.Username] = current
	return nil
}

func (m *memoryStore) devices(_ context.Context, name string, current [32]byte, now time.Time) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var devices []Device
	for k, v := range m.sessions {
		if v.Username == name && v.Expires.After(now) && v.IdleUntil.After(now) {
			d := v.Device
			d.Current = k == current
			devices = append(devices, d)
		}
	}
	slices.SortFunc(devices, func(a, b Device) int { return b.LastSeen.Compare(a.LastSeen) })
	return devices, nil
}

func (m *memoryStore) disconnect(_ context.Context, name, id string, current [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.sessions {
		if v.Username == name && v.ID == id && k != current {
			delete(m.sessions, k)
			return nil
		}
	}
	return ErrInvalid
}

func (m *memoryStore) appendEvent(_ context.Context, name string, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	events := m.history[name]
	m.history[name] = append([]Event{e}, events[:min(len(events), 49)]...)
	return nil
}

func (m *memoryStore) events(_ context.Context, name string) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.history[name]), nil
}

func (m *memoryStore) purgeEvents(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int64
	for name, events := range m.history {
		keep := slices.DeleteFunc(events, func(e Event) bool { return e.At.Before(before) })
		count += int64(len(events) - len(keep))
		m.history[name] = keep
	}
	return count, nil
}
