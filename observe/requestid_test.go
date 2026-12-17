package observe

import (
	"net/http/httptest"
	"testing"
)

func TestRecorderIDReservations(t *testing.T) {
	seen := map[string]bool{}
	var w response
	for i := range 4 * idsPerBatch {
		id := w.nextID()
		if len(id) != idSize || seen[id] || len(w.unusedIDs) >= idsPerBatch*idSize {
			t.Fatalf("invalid ID reservation at request %d", i)
		}
		if i == 0 && (w.unusedIDs != "" || w.batch != 8) {
			t.Fatal("cold request reserved extra IDs")
		}
		seen[id] = true
		batch, unused := w.batch, w.unusedIDs
		w.ResponseWriter = httptest.NewRecorder()
		w.meta = new(requestMeta)
		w.status, w.bytes, w.hijacked = 201, 10, true
		w.reset()
		if w != (response{batch: batch, unusedIDs: unused}) {
			t.Fatal("recorder retained request state or lost the remaining IDs")
		}
	}
}
