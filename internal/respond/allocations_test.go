//go:build alloccheck && !race

package respond

import (
	"reflect"
	"testing"
)

func TestRecordListAllocationBudget(t *testing.T) {
	items := make([]model, 128)
	for i := range items {
		items[i] = model{uint64(i), Input{"Алматы", true, 1200}}
	}
	v := reflect.ValueOf(items)
	p := recordPlan(v.Type())
	dst := make([]byte, 0, 256)
	body := p.appendValue(dst, v)
	if body == nil {
		t.Fatal("record plan rejected the list")
	}
	for _, tc := range []struct {
		name  string
		buf   []byte
		limit float64
	}{{"cold", dst, 3}, {"warm", body[:0], 0}} {
		t.Run(tc.name, func(t *testing.T) {
			got := testing.AllocsPerRun(100, func() {
				if len(p.appendValue(tc.buf, v)) != len(body) {
					t.Fatal("unexpected output length")
				}
			})
			if got > tc.limit {
				t.Fatalf("got %.2f allocations, budget %.0f", got, tc.limit)
			}
		})
	}
}
