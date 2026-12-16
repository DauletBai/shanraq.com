package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/sqltest"
)

var clusterConfig = ClusterConfig{ProbeTimeout: time.Second, RefreshInterval: time.Minute}

func role(writable bool) sqltest.Step {
	return sqltest.Step{SQL: writableSQL, Row: []driver.Value{writable}}
}
func clusterFor(t *testing.T, dbs ...*sql.DB) *Cluster {
	t.Helper()
	c, err := NewCluster(clusterConfig, dbs...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClusterConfiguration(t *testing.T) {
	a, b := sqltest.Open(t), sqltest.Open(t)
	for _, pools := range [][]*sql.DB{{a}, {a, a}, {nil, b}, make([]*sql.DB, 33)} {
		if _, err := NewCluster(clusterConfig, pools...); err == nil {
			t.Fatal("invalid pool list")
		}
	}
	for _, cfg := range []ClusterConfig{{RefreshInterval: time.Second}, {ProbeTimeout: time.Second}} {
		if _, err := NewCluster(cfg, a, b); err == nil {
			t.Fatal("invalid timeout")
		}
	}
	c := clusterFor(t, a, b)
	if err := c.Transaction(t.Context(), nil); err == nil {
		t.Fatal("nil callback")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestClusterRejectsAmbiguousWriter(t *testing.T) {
	a := sqltest.Open(t, role(true), role(false), role(false))
	b := sqltest.Open(t, role(true), sqltest.Step{SQL: writableSQL, Err: io.EOF}, role(true))
	c := clusterFor(t, a, b)
	for _, want := range []error{ErrMultiplePrimaries, ErrNoPrimary} {
		if err := c.Check(t.Context()); err != want {
			t.Fatal(err)
		}
		err := c.Transaction(t.Context(), func(*sql.Tx) error { t.Fatal("unsafe write"); return nil })
		if err != want {
			t.Fatal(err)
		}
	}
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestClusterRechecksBeforeWork(t *testing.T) {
	for _, beginFailure := range []bool{false, true} {
		steps := []sqltest.Step{role(true)}
		if beginFailure {
			steps = append(steps, sqltest.Step{SQL: "BEGIN", Err: io.EOF})
		} else {
			steps = append(steps, sqltest.Step{SQL: "BEGIN"}, role(false), sqltest.Step{SQL: "ROLLBACK"})
		}
		a := sqltest.Open(t, append(steps, role(false))...)
		b := sqltest.Open(t, role(false), role(true), sqltest.Step{SQL: "BEGIN"}, role(true), sqltest.Step{SQL: "insert"}, sqltest.Step{SQL: "COMMIT"})
		c := clusterFor(t, a, b)
		calls := 0
		err := c.Transaction(t.Context(), func(tx *sql.Tx) error {
			calls++
			_, err := tx.ExecContext(t.Context(), "insert")
			return err
		})
		if calls != 1 || err != nil {
			t.Fatal(calls, err)
		}
		r := c.Snapshot()
		if r.PrimaryChanges != 1 || r.Nodes[0].State != "read-only" || r.Nodes[1].State != "writable" || len(r.Nodes[1].ProbeUS) != 2 {
			t.Fatal(r)
		}
	}
}

func TestClusterRetryBound(t *testing.T) {
	failed := sqltest.Step{SQL: "BEGIN", Err: io.EOF}
	a := sqltest.Open(t, role(true), failed, role(true), failed)
	b := sqltest.Open(t, role(false), role(false))
	c := clusterFor(t, a, b)
	err := c.Transaction(t.Context(), func(*sql.Tx) error { t.Fatal("unexpected callback"); return nil })
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestClusterRejectsSupersededSelection(t *testing.T) {
	a := sqltest.Open(t, role(true), role(true), sqltest.Step{SQL: "BEGIN"}, role(true), sqltest.Step{SQL: "ROLLBACK"})
	b := sqltest.Open(t, role(false), role(true))
	c := clusterFor(t, a, b)
	old, err := c.selectPrimary(t.Context(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Check(t.Context()); err != ErrMultiplePrimaries {
		t.Fatal(err)
	}
	if _, _, err = c.begin(t.Context(), old.db); err != ErrMultiplePrimaries {
		t.Fatal(err)
	}
}

func TestClusterSetupBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := sqltest.Open(t, role(true))
		b := sqltest.Open(t, role(false))
		c := clusterFor(t, a, b)
		if err := c.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		conn, err := a.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		start := time.Now()
		_, _, err = c.begin(t.Context(), a)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != clusterConfig.ProbeTimeout {
			t.Fatal(err)
		}
	})
}

func TestClusterNeverReplaysWork(t *testing.T) {
	for _, phase := range []string{"callback", "commit", "panic"} {
		t.Run(phase, func(t *testing.T) {
			end := sqltest.Step{SQL: "ROLLBACK"}
			if phase == "commit" {
				end = sqltest.Step{SQL: "COMMIT", Err: io.ErrUnexpectedEOF}
			}
			a := sqltest.Open(t, role(true), sqltest.Step{SQL: "BEGIN"}, role(true), end)
			b := sqltest.Open(t, role(false))
			c := clusterFor(t, a, b)
			calls := 0
			defer func() {
				value := recover()
				if report := c.Snapshot(); (report.Unconfirmed == 1) != (phase == "commit") || report.Unconfirmed > 1 {
					t.Fatal(report)
				}
				if calls != 1 || (phase == "panic") != (value == "abort") {
					t.Fatal(calls, value)
				}
				if value != nil && value != "abort" {
					panic(value)
				}
			}()
			err := c.Transaction(t.Context(), func(*sql.Tx) error {
				calls++
				switch phase {
				case "callback":
					return io.ErrUnexpectedEOF
				case "panic":
					panic("abort")
				}
				return nil
			})
			if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrCommitUnconfirmed) != (phase == "commit") {
				t.Fatal(err)
			}
		})
	}
}

func TestClusterDiscoverySharedAndBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := sqltest.Open(t, role(true), role(false))
		b := sqltest.Open(t, role(false), role(false))
		c := clusterFor(t, a, b)
		// Block one pool without consuming a scripted query.
		conn, err := a.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if err := c.Check(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		wg.Go(func() {
			if err := c.Check(ctx); err != context.Canceled {
				t.Error(err)
			}
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		conn.Close()
		wg.Wait()
		time.Sleep(time.Minute)
		if err := c.Transaction(t.Context(), func(*sql.Tx) error { t.Fatal("stale route"); return nil }); err != ErrNoPrimary {
			t.Fatal(err)
		}
	})
}

func TestClusterTimeoutAndWorkLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := sqltest.Open(t, role(true), sqltest.Step{SQL: "BEGIN"}, role(true), sqltest.Step{SQL: "insert"}, sqltest.Step{SQL: "COMMIT"})
		b := sqltest.Open(t, role(false), role(false))
		c := clusterFor(t, a, b)
		conn, err := a.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Check(t.Context()); err != ErrNoPrimary {
			t.Fatal(err)
		}
		conn.Close()
		if err = c.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err = c.Transaction(t.Context(), func(tx *sql.Tx) error {
			time.Sleep(2 * time.Second)
			_, err := tx.ExecContext(t.Context(), "insert")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
}
