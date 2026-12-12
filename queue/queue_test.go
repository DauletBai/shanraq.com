package queue

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json/v2"
	"slices"
	"testing"
	"time"
)

type sink struct{ args []any }

func (s *sink) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	s.args = args
	return driver.RowsAffected(1), nil
}

func TestClaimKinds(t *testing.T) {
	handle := func(context.Context, Delivery) error { return nil }
	w := Worker{DB: new(sql.DB), Handlers: map[string]Handler{"report": handle, `mail,"urgent"`: handle}}
	encoded, err := w.claimKinds()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal([]byte(encoded), &got); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{`mail,"urgent"`, "report"}) {
		t.Fatalf("unexpected kinds: %q", got)
	}
}

func TestWorkerRejectsInvalidHandlers(t *testing.T) {
	handle := func(context.Context, Delivery) error { return nil }
	for name, handlers := range map[string]map[string]Handler{
		"empty":           {},
		"missing kind":    {"": handle},
		"missing handler": {"mail": nil, "report": handle},
	} {
		t.Run(name, func(t *testing.T) {
			w := Worker{DB: new(sql.DB), Handlers: handlers}
			if ran, err := w.Once(t.Context()); ran || err == nil {
				t.Fatalf("Once = %v, %v", ran, err)
			}
			if err := w.Run(t.Context(), time.Second); err == nil {
				t.Fatal("Run accepted invalid handlers")
			}
		})
	}
}

func TestEnqueue(t *testing.T) {
	db := new(sink)
	ok, err := Enqueue(t.Context(), db, Job{Kind: "digest", Payload: map[string]int{"id": 5}})
	if err != nil || !ok || db.args[1] != `{"id":5}` || db.args[4] != 5 {
		t.Fatalf("%v %v", err, db.args)
	}
	if _, err = Enqueue(t.Context(), db, Job{Kind: "bad", MaxAttempts: -1}); err == nil {
		t.Error("invalid job")
	}
	if err = dispatch(t.Context(), nil, Delivery{}); err == nil {
		t.Error("missing handler")
	}
	if err = dispatch(t.Context(), func(context.Context, Delivery) error { panic("failed") }, Delivery{}); err == nil {
		t.Error("panic was not recorded")
	}
}
