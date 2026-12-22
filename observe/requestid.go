package observe

import (
	"crypto/rand"
	"encoding/base32"
	"sync"
)

const idSize = 26
const idsPerBatch = 32

// Share only immutable storage between IDs. A retained ID can keep one
// block alive, never a request, a mutable header or a second block.
type idBatch struct {
	slots  [idsPerBatch * idSize]byte
	unused string
}

var requestIDs = sync.Pool{New: func() any { return new(idBatch) }}

// A recorder or serial stream owns a reservation exclusively. Start with
// one ID and grow only when reused. Discarded reservations are never reissued.
type idReserve int

func (r *idReserve) take() string {
	n := max(1, int(*r))
	*r = idReserve(min(n*8, idsPerBatch))
	return takeIDs(n)
}

func (w *response) nextID() string {
	if w.unusedIDs == "" {
		w.unusedIDs = w.batch.take()
	}
	id := w.unusedIDs[:idSize]
	w.unusedIDs = w.unusedIDs[idSize:]
	if len(w.unusedIDs) == 0 {
		w.unusedIDs = ""
	}
	return id
}

// Return up to n complete IDs from one immutable block. A short tail is
// consumed before refilling so concurrent callers never share a range.
func takeIDs(n int) string {
	batch := requestIDs.Get().(*idBatch)
	if batch.unused == "" {
		// Consume all 130 random bits per ID. The whole batch encodes to
		// complete base32 groups, without padding or unused bits.
		var raw [idsPerBatch * idSize * 5 / 8]byte
		rand.Read(raw[:])
		base32.StdEncoding.Encode(batch.slots[:], raw[:])
		clear(raw[:])
		batch.unused = string(batch.slots[:])
		clear(batch.slots[:])
	}
	size := min(n*idSize, len(batch.unused))
	id := batch.unused[:size]
	batch.unused = batch.unused[size:]
	if len(batch.unused) == 0 {
		batch.unused = ""
	}
	requestIDs.Put(batch)
	return id
}
