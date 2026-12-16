package observe

import (
	"crypto/rand"
	"sync"
)

// Amortize system calls across correlation IDs. Only random bytes are
// pooled. Each caller owns its string and consumes a separate slot.
const idSize = 26

type idBatch struct {
	slots     [32 * idSize]byte
	remaining int
}

var requestIDs = sync.Pool{New: func() any { return new(idBatch) }}

func requestID() string {
	batch := requestIDs.Get().(*idBatch)
	if batch.remaining == 0 {
		rand.Read(batch.slots[:])
		batch.remaining = len(batch.slots)
	}
	batch.remaining -= idSize
	slot := batch.slots[batch.remaining : batch.remaining+idSize]
	// Five bits per character, matching the alphabet of crypto/rand.Text.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	for i, b := range slot {
		slot[i] = alphabet[b&31]
	}
	id := string(slot)
	clear(slot)
	requestIDs.Put(batch)
	return id
}
