// Package resource connects typed CRUD stores to a standard HTTP mux.
package resource

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"shanraq.com"
	"shanraq.com/internal/respond"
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

// Register mounts collection and item routes. PUT replaces all writable fields.
// The base path must start with a slash and have no trailing slash.
func Register[T, Input any](mux shanraq.Registrar, base string, store Store[T, Input], validate func(Input) map[string]string) {
	read := func(r *http.Request) (Input, error) {
		in, err := shanraq.Decode[Input](r, 1<<20)
		if err == nil && validate != nil {
			if fields := validate(in); len(fields) > 0 {
				err = &shanraq.Problem{Status: 422, Code: "validation_failed", Fields: fields}
			}
		}
		return in, err
	}
	mux.Handle("GET "+base, respond.Encoded(200, func(r *http.Request) ([]T, error) {
		const defaultLimit = 50
		if r.URL.RawQuery == "" {
			return store.List(r.Context(), 0, defaultLimit)
		}
		q := r.URL.Query()
		var after int64
		var err error
		if q.Has("after") {
			after, err = strconv.ParseInt(q.Get("after"), 10, 64)
		}
		if err != nil || after < 0 {
			return nil, &shanraq.Problem{Status: 400, Code: "invalid_after"}
		}
		limit := defaultLimit
		if q.Has("limit") {
			limit, err = strconv.Atoi(q.Get("limit"))
		}
		if err != nil || limit < 1 || limit > MaxPageSize {
			return nil, &shanraq.Problem{Status: 400, Code: "invalid_limit"}
		}
		return store.List(r.Context(), after, limit)
	}, shanraq.WriteError, respond.ListEncoder[T]()))
	mux.Handle("POST "+base, shanraq.JSON(201, func(r *http.Request) (T, error) {
		in, err := read(r)
		if err != nil {
			var empty T
			return empty, err
		}
		return store.Create(r.Context(), in)
	}))
	item := base + "/{id}"
	mux.Handle("GET "+item, byID(200, func(r *http.Request, id int64) (T, error) {
		return store.Get(r.Context(), id)
	}))
	mux.Handle("PUT "+item, byID(200, func(r *http.Request, id int64) (T, error) {
		in, err := read(r)
		if err != nil {
			var empty T
			return empty, err
		}
		return store.Update(r.Context(), id, in)
	}))
	mux.Handle("DELETE "+item, byID(204, func(r *http.Request, id int64) (struct{}, error) {
		return struct{}{}, store.Delete(r.Context(), id)
	}))
}

func byID[T any](status int, fn func(*http.Request, int64) (T, error)) http.HandlerFunc {
	return shanraq.JSON(status, func(r *http.Request) (T, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			var empty T
			return empty, &shanraq.Problem{Status: 400, Code: "invalid_id"}
		}
		v, err := fn(r, id)
		if errors.Is(err, ErrNotFound) {
			err = &shanraq.Problem{Status: 404, Code: "not_found"}
		}
		return v, err
	})
}
