package resource

import "shanraq.com/resource/store"

// Memory is the shared process-local store for immutable values.
type Memory[T, Input any] = store.Memory[T, Input]

// NewMemory expects a pure constructor that sets the ID and copies writable fields.
func NewMemory[T, Input any](build func(int64, Input) T) *Memory[T, Input] {
	return store.NewMemory(build)
}
