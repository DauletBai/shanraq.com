package books

import (
	"context"
	"database/sql"
	"errors"
	"example.com/integration/internal/authors"
	"example.com/integration/internal/tags"
	_ "github.com/jackc/pgx/v5/stdlib"
	shnrq "shanraq.com"
	"shanraq.com/postgres"
	"slices"
	"testing"
)

func TestExtended(t *testing.T) {
	db, err := sql.Open("pgx", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	repo := Postgres{DB: db}
	raw := `{"key":"3f90c931-64ab-4653-8564-91273aadbf13","day":"2024-02-29","created":"2024-02-29T12:00:00+05:00","amount":"9007199254740993.123456789","price":123,"state":"live","details":{"a":1},"words":["NULL","a,b","a\u0022b","x\\y",""],"counts":[-2,4],"flags":[true,false],"author_id":1,"profile_id":2,"note":"text"}`
	in, bad := decode(shnrq.Input{Body: []byte(raw)})
	if bad.Status != 0 {
		t.Fatal(string(bad.Body))
	}
	row, err := repo.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if row.Amount != in.Amount || row.Day != in.Day || row.Created != "2024-02-29T07:00:00Z" || row.Key != in.Key || row.Price != 123 || !slices.Equal(row.Words.Values(), in.Words.Values()) || !slices.Equal(row.Flags.Values(), in.Flags.Values()) || !slices.Equal(row.Counts.Values(), in.Counts.Values()) || row.Note == nil || *row.Note != "text" {
		t.Fatal(row)
	}
	if err = repo.LinkLabels(ctx, row.ID, 1); err != nil {
		t.Fatal(err)
	}
	q := repo.Query().WhereState("live").WherePrice(123).OrderByPrice(true)
	found, err := q.WhereNote("text").Fetch(ctx, 1, 0)
	if err != nil || len(found) != 1 || found[0].ID != row.ID {
		t.Fatal(found, err)
	}
	found, err = q.WhereNote("x' OR TRUE --").Fetch(ctx, 1, 0)
	if err != nil || len(found) != 0 {
		t.Fatal(found, err)
	}
	found, err = repo.Query().IsNullNote().Fetch(ctx, 1, 0)
	if err != nil || len(found) != 1 || found[0].ID != 1 {
		t.Fatal(found, err)
	}
	found, err = repo.Query().OrderByID(false).Fetch(ctx, 1, 1)
	if err != nil || len(found) != 1 || found[0].ID != row.ID {
		t.Fatal(found, err)
	}
	if _, err = repo.Query().Fetch(ctx, 101, 0); err == nil {
		t.Fatal("unbounded page")
	}
	grouped, err := repo.GroupByAuthorId(ctx, []int64{1, 2})
	if err != nil || len(grouped[1]) != 2 {
		t.Fatal(grouped, err)
	}
	calls := 0
	parents, err := LoadAuthorId(ctx, grouped[1], func(ctx context.Context, ids []int64) ([]authors.Model, error) {
		calls++
		if !slices.Equal(ids, []int64{1}) {
			t.Fatal(ids)
		}
		return (authors.Postgres{DB: db}).GetMany(ctx, ids)
	})
	if err != nil || calls != 1 || parents[1].Name != "A" {
		t.Fatal(parents, calls, err)
	}
	linked, err := LoadLabels(ctx, repo, []int64{1, row.ID}, (tags.Postgres{DB: db}).GetMany)
	if err != nil || len(linked[row.ID]) != 1 || linked[row.ID][0].Name != "T" {
		t.Fatal(linked, err)
	}
	abort := errors.New("abort")
	err = postgres.Transaction(ctx, db, func(tx *sql.Tx) error {
		tr := Postgres{DB: tx}
		if _, err := tr.DeleteMany(ctx, []int64{row.ID}); err != nil {
			return err
		}
		page, err := tr.Query().WhereState("live").Fetch(ctx, 10, 0)
		if err != nil || len(page) != 0 {
			t.Fatal(page, err)
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	ids, err := repo.LabelsIDs(ctx, row.ID, 0, 5)
	if err != nil || !slices.Equal(ids, []int64{1}) {
		t.Fatal(ids, err)
	}
	if err = repo.UnlinkLabels(ctx, row.ID, 1); err != nil {
		t.Fatal(err)
	}
	ids, err = repo.LabelsIDs(ctx, row.ID, 0, 5)
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	rows, err := repo.ListByAuthorId(ctx, 1, 0, 5)
	if err != nil || len(rows) != 2 || rows[0].Note != nil || rows[1].Note == nil {
		t.Fatal(rows, err)
	}
	in.Note = nil
	row, err = repo.Update(ctx, row.ID, in)
	if err != nil || row.Note != nil {
		t.Fatal(row, err)
	}
	rows, err = repo.GetMany(ctx, []int64{row.ID, 1})
	if err != nil || len(rows) != 2 || len(rows[0].Words.Values()) != 5 {
		t.Fatal(rows, err)
	}
}
