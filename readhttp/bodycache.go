package readhttp

import (
	"sync"
	"sync/atomic"
)

// Body storage is shared only after the write has completed. Bound idle
// memory across the entire server, independent of the connection count.
// Contention is a cache miss, never a reason to queue a response.
const idleBodyLimit = 4 << 20

type bodyCache struct {
	shareMedium  atomic.Bool
	mu           sync.Mutex
	bufs         [16][]byte
	count, bytes int
}

// With few connections, local buffers avoid contention and repeated clears.
// Once sockets outnumber the shared slots, limit per-socket retention.
func (c *bodyCache) setConnections(n int) {
	// Callers serialize updates under Server.mu. Avoid invalidating the
	// cache line read by active connections on every accept and close.
	if share := n > len(c.bufs); c.shareMedium.Load() != share {
		c.shareMedium.Store(share)
	}
}

func (c *bodyCache) share(size int) bool {
	return size > retainedLimit || size > localBodyLimit && c.shareMedium.Load()
}

func (c *bodyCache) take(size int) []byte {
	if !c.mu.TryLock() {
		return nil
	}
	defer c.mu.Unlock()
	best := -1
	for i, buf := range c.bufs[:c.count] {
		if cap(buf) >= size && (best < 0 || cap(buf) < cap(c.bufs[best])) {
			best = i
			if cap(buf) == size {
				break
			}
		}
	}
	// Avoid clearing a megabyte after each medium response. On a miss
	// leave room for the next size even if the old workload filled the cache.
	if best < 0 || cap(c.bufs[best]) > 2*size {
		if c.count > 0 && (c.count == len(c.bufs) || c.bytes+size > idleBodyLimit) {
			c.remove(c.count - 1)
		}
		return nil
	}
	return c.remove(best)
}

// Caller holds mu.
func (c *bodyCache) remove(i int) []byte {
	buf := c.bufs[i]
	c.count--
	c.bufs[i] = c.bufs[c.count]
	c.bufs[c.count] = nil
	c.bytes -= cap(buf)
	return buf
}

func (c *bodyCache) put(body []byte) {
	if cap(body) > bodyLimit {
		return
	}
	clear(body[:cap(body)])
	if !c.mu.TryLock() {
		return
	}
	defer c.mu.Unlock()
	if c.count < len(c.bufs) && c.bytes+cap(body) <= idleBodyLimit {
		c.bufs[c.count] = body[:0]
		c.bytes += cap(body)
		c.count++
	}
}
