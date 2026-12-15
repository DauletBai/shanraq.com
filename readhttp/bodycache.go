package readhttp

import "sync"

// Large bodies are shared only after the write has completed. Bound idle
// memory across the entire server, independent of the connection count.
// Contention is a cache miss, never a reason to queue a response.
const idleBodyLimit = 4 << 20

type bodyCache struct {
	mu           sync.Mutex
	bufs         [16][]byte
	count, bytes int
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
	if best < 0 {
		return nil
	}
	buf := c.bufs[best]
	c.count--
	c.bufs[best] = c.bufs[c.count]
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
