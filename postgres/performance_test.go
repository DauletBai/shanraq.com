package postgres

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPoolConfig(t *testing.T) {
	db := new(sql.DB)
	good := PoolConfig{MaxOpen: 8, MaxIdle: 4, MaxIdleTime: time.Minute, MaxLifetime: time.Hour}
	if good.Apply(nil) == nil {
		t.Fatal("accepted a nil pool")
	}
	if err := good.Apply(db); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []PoolConfig{
		{}, {MaxOpen: -1}, {MaxOpen: 2, MaxIdle: 3}, {MaxOpen: 2, MaxIdle: -1},
		{MaxOpen: 2, MaxIdleTime: -1}, {MaxOpen: 2, MaxLifetime: -1},
	} {
		if bad.Apply(db) == nil || db.Stats().MaxOpenConnections != good.MaxOpen {
			t.Fatalf("invalid configuration changed pool: %+v", bad)
		}
	}
}

func TestBatchValues(t *testing.T) {
	got, err := BatchValues(3, 4)
	if err != nil || got != "($1,$2,$3,$4),($5,$6,$7,$8),($9,$10,$11,$12)" {
		t.Fatal(got, err)
	}
	got, err = BatchValues(MaxBatchRows, 128)
	if err != nil || !strings.HasSuffix(got, "$32768)") || strings.Count(got, "(") != MaxBatchRows {
		t.Fatal("incorrect maximum batch", err)
	}
	for _, d := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}, {MaxBatchRows + 1, 1}, {1, 129}} {
		if _, err := BatchValues(d[0], d[1]); err == nil {
			t.Fatal(d)
		}
	}
}

func BenchmarkBatchValues(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := BatchValues(100, 3); err != nil {
			b.Fatal(err)
		}
	}
}

// Exercise internal buffer boundaries and decimal digit transitions.
func TestBatchParameterOrder(t *testing.T) {
	for _, width := range []int{1, 3, 9, 10, 99, 128} {
		var want strings.Builder
		for i := range MaxBatchRows {
			if i > 0 {
				want.WriteByte(',')
			}
			want.WriteByte('(')
			for j := range width {
				if j > 0 {
					want.WriteByte(',')
				}
				fmt.Fprintf(&want, "$%d", i*width+j+1)
			}
			want.WriteByte(')')
		}
		got, err := BatchValues(MaxBatchRows, width)
		if err != nil || got != want.String() {
			t.Fatalf("wrong placeholder sequence for %d columns", width)
		}
	}
}
