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
	item := func(method string) Action {
		return func(ctx context.Context, in Input) Reply {
			id, ok := decimal(string(in.Param))
			if !ok || id == 0 || len(in.Query) != 0 {
				return JSON(400, "invalid item")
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
				return stored(200, row, err)
			default:
				row, err := db.Get(ctx, id)
				return stored(200, row, err)
			}
		}
	}
	return Resource{
		List: func(ctx context.Context, in Input) Reply {
			after, limit := int64(0), int64(50)
			for key, values := range in.Query {
				if len(values) != 1 {
					return JSON(400, "invalid query")
				}
				n, ok := decimal(values[0])
				if !ok {
					return JSON(400, "invalid query")
				}
				switch key {
				case "after":
					after = n
				case "limit":
					if n < 1 || n > store.MaxPageSize {
						return JSON(400, "invalid limit")
					}
					limit = n
				default:
					return JSON(400, "invalid query")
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
				return JSON(400, "invalid query")
			}
			v, bad := decode(in)
			if bad.Status != 0 {
				return bad
			}
			row, err := db.Create(ctx, v)
			return stored(201, row, err)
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

func stored[T any](status int, row T, err error) Reply {
	if err != nil {
		return storeError(err)
	}
	if enc, ok := any(&row).(interface {
		ShanraqJSONEncoder() func([]byte, T) ([]byte, error)
	}); ok {
		body, err := enc.ShanraqJSONEncoder()(nil, row)
		if err != nil {
			return JSON(500, "internal error")
		}
		return Reply{Status: status, Body: body}
	}
	return JSON(status, &row)
}

func storeError(err error) Reply {
	if errors.Is(err, store.ErrNotFound) {
		return JSON(404, "not found")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return JSON(503, "unavailable")
	}
	return JSON(500, "internal error")
}
