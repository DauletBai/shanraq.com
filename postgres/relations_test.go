package postgres

import (
	"context"
	"testing"
)

type related int64

func (r related) ShanraqID() int64 { return int64(r) }
func TestLoadRelated(t *testing.T) {
	calls := 0
	fetch := func(_ context.Context, keys []int64) ([]related, error) {
		calls++
		if len(keys) != 2 || keys[0] != 3 || keys[1] != 2 {
			t.Fatal(keys)
		}
		return []related{2}, nil
	}
	for _, ids := range [][]int64{nil, {0}, {-1}, make([]int64, 257), {3, 2, 3}} {
		result, err := LoadRelated(t.Context(), ids, fetch)
		if len(ids) == 3 {
			if err != nil || len(result) != 1 || result[2] != 2 {
				t.Fatal(result, err)
			}
		} else if (err == nil) != (len(ids) == 0) {
			t.Fatal(ids, err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
