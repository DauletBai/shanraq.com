// Package store defines the shared CRUD contract for JetHTTP and compatibility handlers.
package store

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("resource not found")

// MaxPageSize limits HTTP collections and generated cursor pages.
const MaxPageSize = 100

// Store separates server-assigned fields in T from writable fields in Input.
// List returns at most limit records with IDs greater than after, in ascending order.
type Store[T, Input any] interface {
	List(ctx context.Context, after int64, limit int) ([]T, error)
	Get(ctx context.Context, id int64) (T, error)
	Create(ctx context.Context, in Input) (T, error)
	Update(ctx context.Context, id int64, in Input) (T, error)
	Delete(ctx context.Context, id int64) error
}
