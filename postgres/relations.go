package postgres

import (
	"context"
	"errors"
)

// LoadRelated fetches each distinct target once. Missing rows are absent from
// the result. Pass a tenant-scoped fetch function when access is restricted.
func LoadRelated[T interface{ ShanraqID() int64 }](ctx context.Context, ids []int64, fetch func(context.Context, []int64) ([]T, error)) (map[int64]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) > MaxBatchRows {
		return nil, errors.New("postgres: too many references")
	}
	keys := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, errors.New("postgres: invalid reference")
		}
		if !seen[id] {
			keys = append(keys, id)
			seen[id] = true
		}
	}
	result := make(map[int64]T, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	rows, err := fetch(ctx, keys)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id := row.ShanraqID()
		if !seen[id] {
			return nil, errors.New("postgres: unexpected related row")
		}
		delete(seen, id)
		result[id] = row
	}
	return result, nil
}
