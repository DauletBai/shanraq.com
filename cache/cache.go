// Package cache stores typed JSON values in memory or PostgreSQL.
package cache

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type store interface {
	get(context.Context, string) ([]byte, error)
	put(context.Context, string, []byte, time.Duration, []string) error
	remove(context.Context, string) error
	invalidate(context.Context, []string) error
	prune(context.Context) (int64, error)
}

// Cache coordinates loads for one store. Share one instance across handlers.
type Cache struct {
	store   store
	writes  sync.RWMutex
	mu      sync.Mutex
	pending map[string]*flight
}

type flight struct {
	done chan struct{}
	tags []string
	data []byte
	err  error
}

func newCache(s store) *Cache {
	return &Cache{store: s, pending: make(map[string]*flight)}
}

func valid(s string) bool {
	return len(s) <= 512 && strings.TrimSpace(s) != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validate(ttl time.Duration, tags []string) error {
	if ttl <= 0 {
		return errors.New("cache: positive TTL required")
	}
	for _, tag := range tags {
		if !valid(tag) {
			return errors.New("cache: invalid tag")
		}
	}
	return nil
}

var errKey = errors.New("cache: invalid key")

// Get returns a fresh copy of a value. A miss returns the zero value, false and nil.
func Get[T any](ctx context.Context, c *Cache, key string) (T, bool, error) {
	var v T
	if !valid(key) {
		return v, false, errKey
	}
	if err := ctx.Err(); err != nil {
		return v, false, err
	}
	data, err := c.store.get(ctx, "value:"+key)
	if err != nil || data == nil {
		return v, false, err
	}
	err = json.Unmarshal(data, &v)
	return v, err == nil, err
}

// Set replaces the value, expiration and tags of key.
func Set[T any](ctx context.Context, c *Cache, key string, value T, ttl time.Duration, tags ...string) error {
	if !valid(key) {
		return errKey
	}
	if err := validate(ttl, tags); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.change(ctx, "value:"+key, nil, func() error {
		return c.store.put(ctx, "value:"+key, data, ttl, tags)
	})
}

// Delete removes a typed value. Missing keys are ignored.
func (c *Cache) Delete(ctx context.Context, key string) error {
	if !valid(key) {
		return errKey
	}
	return c.change(ctx, "value:"+key, nil, func() error { return c.store.remove(ctx, "value:"+key) })
}

// Invalidate removes values and HTTP responses matching any supplied tag.
func (c *Cache) Invalidate(ctx context.Context, tags ...string) error {
	if len(tags) == 0 {
		return errors.New("cache: tag required")
	}
	for _, tag := range tags {
		if !valid(tag) {
			return errors.New("cache: invalid tag")
		}
	}
	return c.change(ctx, "", tags, func() error { return c.store.invalidate(ctx, tags) })
}

func matches(tags, other []string) bool {
	for _, tag := range tags {
		if slices.Contains(other, tag) {
			return true
		}
	}
	return false
}

// Serialize explicit mutations against write-back, never against the loader.
// Detached loads can finish for their original callers but cannot refill the key.
func (c *Cache) change(ctx context.Context, key string, tags []string, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writes.Lock()
	defer c.writes.Unlock()
	if err := fn(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if key != "" {
		delete(c.pending, key)
	} else {
		for k, f := range c.pending {
			if matches(f.tags, tags) {
				delete(c.pending, k)
			}
		}
	}
	return nil
}

// Remember loads a missing value once per key and Cache. The first caller
// supplies the loader context. Other callers can stop waiting independently.
// Use the same type, TTL, tags and loader for every use of a key.
func Remember[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, load func(context.Context) (T, error), tags ...string) (T, error) {
	var v T
	if !valid(key) {
		return v, errKey
	}
	if load == nil {
		return v, errors.New("cache: loader required")
	}
	if err := validate(ttl, tags); err != nil {
		return v, err
	}
	data, err := c.remember(ctx, "value:"+key, ttl, tags, func() ([]byte, error) {
		value, err := load(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	})
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(data, &v)
	return v, err
}

func (c *Cache) remember(ctx context.Context, key string, ttl time.Duration, tags []string, load func() ([]byte, error)) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if f := c.pending[key]; f != nil {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-f.done:
			return f.data, f.err
		}
	}
	f := &flight{done: make(chan struct{}), tags: slices.Clone(tags)}
	c.pending[key] = f
	c.mu.Unlock()
	// A panic still propagates to the leader. Always release the waiters.
	defer func() {
		c.mu.Lock()
		if c.pending[key] == f {
			delete(c.pending, key)
		}
		if f.data == nil && f.err == nil {
			f.err = errors.New("cache: load interrupted")
		}
		close(f.done)
		c.mu.Unlock()
	}()
	f.data, f.err = c.store.get(ctx, key)
	if f.err != nil || f.data != nil {
		return f.data, f.err
	}
	f.data, f.err = load()
	if f.err != nil {
		return nil, f.err
	}
	c.writes.RLock()
	defer c.writes.RUnlock()
	c.mu.Lock()
	current := c.pending[key] == f
	c.mu.Unlock()
	f.err = ctx.Err()
	if current && f.err == nil {
		f.err = c.store.put(ctx, key, f.data, ttl, f.tags)
	}
	return f.data, f.err
}

// Prune physically removes expired entries and returns the number removed.
func (c *Cache) Prune(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return c.store.prune(ctx)
}

// RunCleanup prunes immediately and periodically until cancellation or error.
func (c *Cache) RunCleanup(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return errors.New("cache: positive cleanup interval required")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := c.Prune(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
