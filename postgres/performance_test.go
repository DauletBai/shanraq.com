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

func TestBatchValuePrefixes(t *testing.T) {
	for rows := 1; rows <= MaxBatchRows; rows++ {
		for cols := 1; cols <= 5; cols++ {
			got, err := BatchValues(rows, cols)
			if err != nil || got != buildValues(rows, cols) {
				t.Fatalf("%dx%d: %q %v", rows, cols, got, err)
			}
		}
	}
}

func TestWarmBatchValuesAllocations(t *testing.T) {
	for cols := 1; cols <= 4; cols++ {
		if n := testing.AllocsPerRun(100, func() {
			sql, err := BatchValues(MaxBatchRows, cols)
			if err != nil || len(sql) == 0 {
				panic("missing batch")
			}
		}); n != 0 {
			t.Fatalf("width %d: %v allocations per warm call", cols, n)
		}
	}
}

func BenchmarkBatchShape(b *testing.B) {
	for _, rows := range []int{1, 8, 16, 17, 100, 256} {
		b.Run(fmt.Sprint(rows), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := BatchValues(rows, 2); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestBatchIDs(t *testing.T) {
	for _, tt := range []struct {
		in   []int64
		want string
	}{
		{nil, "{}"},
		{[]int64{42, 5, 42}, "{42,5,42}"},
		{[]int64{-1 << 63, 0, 1<<63 - 1}, "{-9223372036854775808,0,9223372036854775807}"},
	} {
		if got, err := BatchIDs(tt.in); err != nil || got != tt.want {
			t.Fatal(got, err)
		}
	}
	if got, err := BatchIDs(make([]int64, MaxBatchRows)); err != nil || strings.Count(got, ",") != MaxBatchRows-1 {
		t.Fatal(got, err)
	}
	if _, err := BatchIDs(make([]int64, MaxBatchRows+1)); err == nil {
		t.Fatal("oversized ID list")
	}
}
