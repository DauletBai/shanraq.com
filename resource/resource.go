// Package resource connects typed stores to JetHTTP actions.
package resource

import (
	shnrq "shanraq.com"
	"shanraq.com/resource/store"
)

var ErrNotFound = store.ErrNotFound

// MaxPageSize limits HTTP collections and generated cursor pages.
const MaxPageSize = store.MaxPageSize

// Store is the shared CRUD contract for JetHTTP actions.
type Store[T, Input any] = store.Store[T, Input]

// Routes binds a collection to JetHTTP. Decode must validate the complete
// input before a write. A nonzero reply stops dispatch before storage.
func Routes[T, I any](base string, db Store[T, I], decode func(shnrq.Input) (I, shnrq.Reply)) []shnrq.Endpoint {
	return shnrq.CRUD(db, decode).Routes(base)
}
