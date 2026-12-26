package jethttp

import (
	"context"
	"errors"
	"strconv"

	"shanraq.com/resource/store"
)

// CRUD binds list, get, create, full replacement and delete to a shared
// store. Decode must validate the complete input before writing. A nonzero
// reply status stops the operation. Configure authorization separately.
// Set Resource.Patch explicitly when the store supports atomic partial updates.
func CRUD[T, I any](db store.Store[T, I], decode func(Input) (I, Reply)) Resource {
	respond := rowResponder[T]()
	item := func(method string) Action {
		return func(ctx context.Context, in Input) Reply {
			id, ok := decimal(string(in.Param))
			if !ok || id == 0 || len(in.Query) != 0 {
				return Problem(400, "invalid_item", nil)
			}
			switch method {
			case "DELETE":
				if err := db.Delete(ctx, id); err != nil {
					return storeError(err)
				}
				return Reply{Status: 204}
			case "PUT":
				v, bad := decode(in)
				if bad.Status != 0 {
					return bad
				}
				row, err := db.Update(ctx, id, v)
				return respond(200, row, err)
			default:
				row, err := db.Get(ctx, id)
				return respond(200, row, err)
			}
		}
	}
	return Resource{
		List: func(ctx context.Context, in Input) Reply {
			after, limit := int64(0), int64(50)
			for key, values := range in.Query {
				if len(values) != 1 {
					return Problem(400, "invalid_query", nil)
				}
				n, ok := decimal(values[0])
				if !ok {
					return Problem(400, "invalid_query", nil)
				}
				switch key {
				case "after":
					after = n
				case "limit":
					if n < 1 || n > store.MaxPageSize {
						return Problem(400, "invalid_limit", nil)
					}
					limit = n
				default:
					return Problem(400, "invalid_query", nil)
				}
			}
			rows, err := db.List(ctx, after, int(limit))
			if err != nil {
				return storeError(err)
			}
			return JSON(200, rows)
		},
		Get: item("GET"), Replace: item("PUT"), Delete: item("DELETE"),
		Create: func(ctx context.Context, in Input) Reply {
			if len(in.Query) != 0 {
				return Problem(400, "invalid_query", nil)
			}
			v, bad := decode(in)
			if bad.Status != 0 {
				return bad
			}
			row, err := db.Create(ctx, v)
			return respond(201, row, err)
		},
	}
}

func decimal(v string) (int64, bool) {
	if len(v) == 0 || v[0] < '0' || v[0] > '9' || len(v) > 1 && v[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

// Generated models explicitly opt into resolving a stateless encoder once.
// Older encoders may depend on the current row, so keep their per-row lookup.
func rowResponder[T any]() func(int, T, error) Reply {
	if model, ok := any(new(T)).(interface {
		ShanraqStaticJSONEncoder() func([]byte, T) ([]byte, error)
	}); ok {
		if encode := model.ShanraqStaticJSONEncoder(); encode != nil {
			return func(status int, row T, err error) Reply {
				if err != nil {
					return storeError(err)
				}
				return encoded(status, row, encode)
			}
		}
	}
	return stored[T]
}

func encoded[T any](status int, row T, encode func([]byte, T) ([]byte, error)) Reply {
	body, err := encode(nil, row)
	if err != nil {
		return Problem(500, "internal_error", nil)
	}
	return Reply{Status: status, Body: body}
}

func stored[T any](status int, row T, err error) Reply {
	if err != nil {
		return storeError(err)
	}
	if enc, ok := any(&row).(interface {
		ShanraqJSONEncoder() func([]byte, T) ([]byte, error)
	}); ok {
		return encoded(status, row, enc.ShanraqJSONEncoder())
	}
	return JSON(status, &row)
}

func storeError(err error) Reply {
	if errors.Is(err, store.ErrNotFound) {
		return Problem(404, "not_found", nil)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return Problem(503, "unavailable", nil)
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		switch state.SQLState() {
		case "23503", "23505":
			return Problem(409, "conflict", nil)
		case "23514", "23502":
			return Problem(422, "validation_failed", nil)
		}
	}
	return Problem(500, "internal_error", nil)
}

// Problem builds the API error envelope. Supply stable public codes only.
func Problem(status int, code string, fields map[string]string) Reply {
	return JSON(status, struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields,omitempty"`
	}{code, fields})
}
