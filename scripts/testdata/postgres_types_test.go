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
	"shanraq.com/resource"
	"shanraq.com/resource/types"
	"shanraq.com/validation"
	"slices"
	"strconv"
	"strings"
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
	svc := Service(repo, func(_ context.Context, subject string, op resource.Operation, id int64) bool {
		return subject == "editor" && op == resource.Replace && id == row.ID
	}, validation.For("price", func(v Input) types.Money { return v.Price }, validation.Min(types.Money(1))))
	replace := svc.Actions().Replace
	for _, step := range []struct {
		who, price string
		status     int
	}{{"viewer", "456", 403}, {"editor", "0", 422}, {"editor", "456", 200}, {"editor", "123", 200}} {
		request := shnrq.Input{Subject: step.who, Param: []byte(strconv.FormatInt(row.ID, 10)), Body: []byte(strings.Replace(raw, `"price":123`, `"price":`+step.price, 1))}
		if result := replace(ctx, request); result.Status != step.status {
			t.Fatal(step, result.Status, string(result.Body))
		}
		actual, err := repo.Get(ctx, row.ID)
		want := types.Money(123)
		if step.status == 200 && step.price == "456" {
			want = 456
		}
		if err != nil || actual.Price != want {
			t.Fatal(step, actual.Price, err)
		}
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
