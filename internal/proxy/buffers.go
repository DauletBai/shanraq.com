// Package proxy shares bounded reverse proxy scratch storage between tools.
package proxy

// Buffers retains at most cap(p) idle 32 KiB response copy buffers.
// Each proxy owns its pool. A burst does not block on an empty or full pool.
type Buffers chan []byte

func (p Buffers) Get() []byte {
	select {
	case b := <-p:
		return b
	default:
		return make([]byte, 32<<10)
	}
}

func (p Buffers) Put(b []byte) {
	select {
	case p <- b:
	default:
	}
}
