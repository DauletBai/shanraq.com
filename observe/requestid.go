package observe

import (
	"crypto/rand"
	"sync"
)

const idSize = 26

// Share only immutable storage between IDs. A retained ID can keep one
// block alive, never a request, a mutable header or a second block.
type idBatch struct {
	slots  [32 * idSize]byte
	unused string
}

var requestIDs = sync.Pool{New: func() any { return new(idBatch) }}

func requestID() string {
	batch := requestIDs.Get().(*idBatch)
	if batch.unused == "" {
		rand.Read(batch.slots[:])
		// Five independent bits per character, as in crypto/rand.Text.
		const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
		for i, b := range batch.slots {
			batch.slots[i] = alphabet[b&31]
		}
		batch.unused = string(batch.slots[:])
		clear(batch.slots[:])
	}
	id := batch.unused[:idSize]
	batch.unused = batch.unused[idSize:]
	requestIDs.Put(batch)
	return id
}
