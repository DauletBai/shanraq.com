// Package admission contains the experimental driver-independent write gate
// for the mixed PostgreSQL benchmark. The database pool still sets the hard cap.
package admission

import (
	"context"
	"sync/atomic"
	"time"
)

type Gate struct {
	readers atomic.Int64
	writers chan struct{}
	waited  atomic.Int64
}

func New(writers int) *Gate {
	if writers < 1 {
		panic("invalid write capacity")
	}
	return &Gate{writers: make(chan struct{}, writers)}
}

type Permit struct {
	g    *Gate
	read bool
}

// Enter counts reads from arrival until the caller releases the database
// connection. Writers can borrow unused capacity while no reads are pending.
// A read never preempts admitted writes. Queued writes use FIFO channel sends.
func (g *Gate) Enter(ctx context.Context, read bool) (Permit, error) {
	if err := ctx.Err(); err != nil {
		return Permit{}, err
	}
	if read {
		g.readers.Add(1)
		return Permit{g, true}, nil
	}
	select {
	case g.writers <- struct{}{}:
		return Permit{g, false}, nil
	default:
	}
	if g.readers.Load() == 0 {
		return Permit{}, nil
	}
	start := time.Now()
	select {
	case g.writers <- struct{}{}:
		g.waited.Add(time.Since(start).Nanoseconds())
		if err := ctx.Err(); err != nil {
			<-g.writers
			return Permit{}, err
		}
		return Permit{g, false}, nil
	case <-ctx.Done():
		return Permit{}, ctx.Err()
	}
}

func (p Permit) Release() {
	if p.g == nil {
		return
	}
	if p.read {
		p.g.readers.Add(-1)
	} else {
		<-p.g.writers
	}
}

func (g *Gate) WaitNS() int64 { return g.waited.Load() }
