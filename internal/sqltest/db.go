// Package sqltest scripts single-connection database/sql interactions for
// offline tests. PostgreSQL integration tests exercise the SQL itself.
package sqltest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

// Step matches one operation by a fragment of SQL or a transaction command.
// A nil Args skips argument checks. An empty Row returns no rows.
type Step struct {
	SQL    string
	Args   []any
	Row    []driver.Value
	Result driver.Result
	Err    error
}

type script struct {
	t     *testing.T
	steps []Step
}

// Open requires every step to run in order, including commits and rollbacks.
func Open(t *testing.T, steps ...Step) *sql.DB {
	s := &script{t, steps}
	db := sql.OpenDB(s)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		db.Close()
		if len(s.steps) > 0 {
			t.Errorf("missing database operation %q (%d remaining)", s.steps[0].SQL, len(s.steps))
		}
	})
	return db
}

func (s *script) next(query string, args []driver.NamedValue) Step {
	if len(s.steps) == 0 || !strings.Contains(query, s.steps[0].SQL) {
		err := fmt.Errorf("unexpected database operation %q", query)
		s.t.Error(err)
		return Step{Err: err}
	}
	step := s.steps[0]
	s.steps = s.steps[1:]
	if step.Args != nil {
		got := make([]any, len(args))
		for i, arg := range args {
			got[i] = arg.Value
		}
		if !reflect.DeepEqual(got, step.Args) {
			s.t.Errorf("%q arguments = %#v, want %#v", step.SQL, got, step.Args)
		}
	}
	return step
}

func (s *script) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *script) Driver() driver.Driver                        { return nil }
func (s *script) Close() error                                 { return nil }
func (s *script) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("unexpected prepare") }
func (s *script) Begin() (driver.Tx, error)                    { return s, s.next("BEGIN", nil).Err }
func (s *script) Commit() error                                { return s.next("COMMIT", nil).Err }
func (s *script) Rollback() error                              { return s.next("ROLLBACK", nil).Err }

func (s *script) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	step := s.next(q, args)
	if step.Result == nil {
		step.Result = driver.RowsAffected(1)
	}
	return step.Result, step.Err
}
func (s *script) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	step := s.next(q, args)
	return &rows{step.Row}, step.Err
}

type rows struct{ row []driver.Value }

func (r *rows) Columns() []string { return make([]string, len(r.row)) }
func (r *rows) Close() error      { return nil }
func (r *rows) Next(dest []driver.Value) error {
	if len(r.row) == 0 {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}
