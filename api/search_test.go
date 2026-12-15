package api

import (
	"fmt"
	"reflect"
	"testing"

	"shanraq.com/resource"
)

func BenchmarkMemorySearch(b *testing.B) {
	ctx := b.Context()
	store := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { in.ID = id; return in })}
	for i := range 1000 {
		if _, err := store.Create(ctx, record{Name: fmt.Sprintf("product-%03d", i%100), Active: i%2 == 0}); err != nil {
			b.Fatal(err)
		}
	}
	for _, order := range []string{"id", "-name", "active"} {
		b.Run(order, func(b *testing.B) {
			q, err := parse("sort="+order, "/api/v1/products", columns, key)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				rows, err := store.Search(ctx, q)
				if err != nil || len(rows) != q.Limit()+1 {
					b.Fatal(len(rows), err)
				}
			}
		})
	}
}

// Rebuild the query from each returned cursor, including ties across pages.
func TestMemorySearchPagination(t *testing.T) {
	ctx := t.Context()
	store := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { in.ID = id; return in })}
	for _, r := range []record{{Name: "Шай", Active: true}, {Name: "Tea"}, {Name: "Tea", Active: true}, {Name: "A"}, {Name: "Tea"}} {
		if _, err := store.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	for order, want := range map[string]string{
		"id": "12345", "-id": "54321", "name": "42351", "-name": "15324", "active": "24513", "-active": "31542",
	} {
		t.Run(order, func(t *testing.T) {
			var got, cursor string
			for page := 0; page < 5; page++ {
				q, err := parse("sort="+order+"&limit=2"+cursor, "/api/v1/products", columns, key)
				if err != nil {
					t.Fatal(err)
				}
				rows, err := store.Search(ctx, q)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range rows[:min(q.Limit(), len(rows))] {
					got += fmt.Sprint(r.ID)
				}
				if len(rows) <= q.Limit() {
					break
				}
				next, err := q.next(rows[q.Limit()-1])
				if err != nil {
					t.Fatal(err)
				}
				cursor = "&cursor=" + next
			}
			if got != want {
				t.Errorf("IDs across pages = %q, want %q", got, want)
			}
		})
	}
}

func TestRouteQueryParity(t *testing.T) {
	const path = "/api/v1/products"
	read := routeQuery(path, columns, key)
	for _, raw := range []string{"", "limit=1", "limit=100", "limit=001", "limit=0001", "limit=+1", "limit=%2B1", "limit=1&limit=2", "limit=10;", "limit=101", "limit=0", "limit=", "limit=%", "limit=2&sort=-name", "filter[active]=false", "cursor=", ""} {
		got, err := read(raw)
		want, parseErr := parse(raw, path, columns, key)
		if !reflect.DeepEqual(err, parseErr) {
			t.Fatalf("%q: got %v, want %v", raw, err, parseErr)
		}
		if err != nil {
			continue
		}
		sql, args := got.PostgreSQL()
		expected, params := want.PostgreSQL()
		if sql != expected || !reflect.DeepEqual(args, params) || got.position != want.position {
			t.Fatalf("%q: %s %v %+v, want %s %v %+v", raw, sql, args, got.position, expected, params, want.position)
		}
	}
}

func TestIDCursorAcrossDeletes(t *testing.T) {
	ctx := t.Context()
	store := Memory[record, record]{resource.NewMemory(func(id int64, in record) record { in.ID = id; return in })}
	for range 8 {
		if _, err := store.Create(ctx, record{}); err != nil {
			t.Fatal(err)
		}
	}
	read := routeQuery("/api/v1/products", columns, key)
	q, err := read("limit=2")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.Search(ctx, q)
	if err != nil || len(rows) != 3 || rows[2].ID != 3 {
		t.Fatal(rows, err)
	}
	next, err := q.next(rows[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2, 4, 6} {
		if err := store.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	q, err = read("cursor=" + next + "&limit=3")
	if err != nil {
		t.Fatal(err)
	}
	rows, err = store.Search(ctx, q)
	if err != nil || len(rows) != 4 || rows[0].ID != 3 || rows[1].ID != 5 || rows[2].ID != 7 || rows[3].ID != 8 {
		t.Fatal(rows, err)
	}
}
