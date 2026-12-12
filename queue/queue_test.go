package queue

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
)

type sink struct{ args []any }

func (s *sink) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	s.args = args
	return driver.RowsAffected(1), nil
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
