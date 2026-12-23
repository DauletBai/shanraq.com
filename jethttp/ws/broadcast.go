package ws

import (
	"net"
	"time"
)

const largeMessage = 4 << 10

// Small events own a complete wire frame. Large events own the payload
// and use the same scatter/gather path as direct replies.
type event struct {
	data  []byte
	large bool
}

// Only the writer consumes out. Collect at most one short burst already
// waiting, without delaying the first event or holding writeMu in user code.
// The first event was authorized by write. Check every additional event.
func (p *peer) broadcast(c net.Conn, first event) bool {
	if first.large {
		return p.send(c, frame{textFrame, first.data})
	}
	var events [8][]byte
	events[0] = first.data
	count, size := 1, len(first.data)
	for limit := min(len(p.out)+1, len(events)); count < limit && size < p.writer.Size(); count++ {
		select {
		case <-p.done:
			return true
		default:
		}
		next := <-p.out
		if next.large && !p.writeGroup(c, events[:count], size) {
			return false
		}
		if !p.authorized() {
			p.stop(closing(1008))
			return true
		}
		if next.large {
			return p.send(c, frame{textFrame, next.data})
		}
		events[count] = next.data
		size += len(next.data)
	}
	return p.writeGroup(c, events[:count], size)
}

func (p *peer) writeGroup(c net.Conn, events [][]byte, size int) bool {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	select {
	case <-p.done:
		return true
	default:
	}
	if c.SetWriteDeadline(time.Now().Add(p.server.cfg.WriteTimeout)) != nil {
		return false
	}
	if len(events) == 1 {
		// The shared frame is already complete. No per-socket copy.
		n, err := c.Write(events[0])
		if err != nil || n != size {
			c.Close()
			return false
		}
		return true
	}
	if tcp, ok := c.(*net.TCPConn); ok {
		return p.writeParts(tcp, events, size)
	}
	for _, data := range events {
		if _, err := p.writer.Write(data); err != nil {
			c.Close()
			return false
		}
	}
	if p.writer.Flush() != nil {
		c.Close()
		return false
	}
	return true
}
