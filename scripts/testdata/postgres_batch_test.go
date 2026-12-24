// Copied into the generated products package in a disposable database.
package products

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"shanraq.com/postgres"
)

func TestPostgresBatches(t *testing.T) {
	db, err := sql.Open("pgx", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	repo := Postgres{DB: db}
	if _, err = db.ExecContext(ctx, "CREATE TEMP TABLE products (LIKE public.products INCLUDING ALL)"); err != nil {
		t.Fatal(err)
	}
	first, second := Input{Name: "O'Reilly", Active: true}, Input{Name: "second"}
	if n, err := repo.InsertBatch(ctx, []Input{first, second}); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	ids := []int64{2, 900, 1, 2}
	got, err := repo.GetMany(ctx, ids)
	if err != nil || len(got) != 3 || got[0].Input != second || got[1].Input != first || got[2] != got[0] {
		t.Fatal(got, err)
	}
	abort := errors.New("abort")
	gate, err := postgres.NewGate(1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = gate.Transaction(ctx, db, func(tx *sql.Tx) error {
		r := Postgres{DB: tx}
		replacement := Input{Name: "replacement"}
		if n, err := r.UpdateMany(ctx, ids, replacement); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		changed, err := r.GetMany(ctx, ids)
		if err != nil || len(changed) != 3 || changed[0].Input != replacement || changed[1].Input != replacement {
			t.Fatal(changed, err)
		}
		if n, err := r.DeleteMany(ctx, ids); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		if left, err := r.GetMany(ctx, ids); err != nil || len(left) != 0 {
			t.Fatal(left, err)
		}
		return abort
	})
	if !errors.Is(err, abort) || gate.Stats() != (postgres.GateStats{}) || db.Stats().InUse != 0 {
		t.Fatal(err, gate.Stats(), db.Stats())
	}
	got, err = repo.GetMany(ctx, ids)
	if err != nil || len(got) != 3 || got[0].Input != second || got[1].Input != first {
		t.Fatal(got, err)
	}
	// Reuse the same one-connection pool after rollback. The successful
	// transaction must be visible to a subsequent call outside the gate.
	err = gate.Transaction(ctx, db, func(tx *sql.Tx) error {
		r := Postgres{DB: tx}
		n, err := r.DeleteMany(ctx, ids)
		if err == nil && n != 2 {
			return errors.New("incorrect committed row count")
		}
		return err
	})
	if err != nil || db.Stats().InUse != 0 || gate.Stats().Active != 0 {
		t.Fatal(err, gate.Stats(), db.Stats())
	}
	if left, err := repo.GetMany(ctx, ids); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

func TestBatchBoundsBeforeSQL(t *testing.T) {
	var repo Postgres
	ctx := t.Context()
	if n, err := repo.InsertBatch(ctx, nil); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := repo.DeleteMany(ctx, nil); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := repo.UpdateMany(ctx, nil, Input{}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if got, err := repo.GetMany(ctx, nil); len(got) != 0 || err != nil {
		t.Fatal(got, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.DeleteMany(canceled, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ids := make([]int64, postgres.MaxBatchRows+1)
	if _, err := repo.GetMany(ctx, ids); err == nil {
		t.Fatal("oversized read")
	}
	if _, err := repo.InsertBatch(ctx, make([]Input, len(ids))); err == nil {
		t.Fatal("oversized insert")
	}
	if _, err := repo.DeleteMany(ctx, ids); err == nil {
		t.Fatal("oversized delete")
	}
	if _, err := repo.UpdateMany(ctx, ids, Input{}); err == nil {
		t.Fatal("oversized update")
	}
}
