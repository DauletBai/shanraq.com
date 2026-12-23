package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"shanraq.com/observe/cluster"
)

var (
	ErrNoPrimary         = errors.New("postgres: no writable primary available")
	ErrMultiplePrimaries = errors.New("postgres: multiple writable primaries detected")
	// ErrCommitUnconfirmed marks a failed Commit call. Inspect the underlying
	// error and reconcile the operation before deciding whether to retry.
	ErrCommitUnconfirmed = errors.New("postgres: commit not confirmed")
)

const writableSQL = `SELECT NOT pg_catalog.pg_is_in_recovery()
    AND pg_catalog.current_setting('transaction_read_only') = 'off'`

// ClusterConfig bounds discovery and the lifetime of its cached result.
type ClusterConfig struct {
	ProbeTimeout    time.Duration
	RefreshInterval time.Duration
}

// Cluster discovers an externally managed primary. Each pool must address
// one distinct server of the same database. The caller owns the pools.
type Cluster struct {
	cfg         ClusterConfig
	pools       []*sql.DB
	mu          sync.Mutex
	checking    *discovery
	last        *discovery
	monitor     *cluster.ClusterMonitor
	previous    *sql.DB
	switches    uint64
	unconfirmed atomic.Uint64
}

type discovery struct {
	done    chan struct{}
	expires time.Time
	db      *sql.DB
	err     error
}

// NewCluster validates the configuration without opening any connections.
func NewCluster(cfg ClusterConfig, pools ...*sql.DB) (*Cluster, error) {
	if cfg.ProbeTimeout <= 0 || cfg.RefreshInterval <= 0 {
		return nil, errors.New("postgres: probe timeout and refresh interval must be positive")
	}
	if len(pools) < 2 || len(pools) > 32 {
		return nil, errors.New("postgres: expected 2 to 32 database pools")
	}
	for i, db := range pools {
		if db == nil || slices.Contains(pools[:i], db) {
			return nil, errors.New("postgres: expected distinct non-nil pools")
		}
	}
	return &Cluster{cfg: cfg, pools: slices.Clone(pools), monitor: cluster.NewClusterMonitor("postgres", len(pools))}, nil
}

// Snapshot copies the latest discovery and pool statistics without opening
// connections. A read-only result does not establish replication status.
func (c *Cluster) Snapshot() cluster.ClusterSnapshot {
	c.mu.Lock()
	d := c.monitor.Snapshot()
	d.PrimaryChanges = c.switches
	c.mu.Unlock()
	d.Unconfirmed = c.unconfirmed.Load()
	for i, db := range c.pools {
		stats := db.Stats()
		n := &d.Nodes[i]
		n.Open, n.InUse, n.MaxOpen, n.Waits = stats.OpenConnections, stats.InUse, stats.MaxOpenConnections, stats.WaitCount
	}
	return d
}

// Check refreshes the primary selection for a readiness probe. Concurrent
// checks share a discovery round. A canceled waiter leaves the round running
// within its own budget so it cannot cancel other callers' probes.
func (c *Cluster) Check(ctx context.Context) error {
	_, err := c.selectPrimary(ctx, nil, true)
	return err
}

func (c *Cluster) selectPrimary(ctx context.Context, failed *discovery, force bool) (*discovery, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	d := c.last
	// Only refresh the failed generation once even if many transactions
	// lose it together.
	if c.checking != nil {
		d = c.checking
	} else if d == nil || force || d == failed || !time.Now().Before(d.expires) {
		d = &discovery{done: make(chan struct{})}
		c.checking = d
		go c.discover(d)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.done:
		return d, d.err
	}
}

func (c *Cluster) discover(d *discovery) {
	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.ProbeTimeout)
	defer cancel()
	type result struct {
		state   string
		elapsed time.Duration
	}
	results := make([]result, len(c.pools))
	var wg sync.WaitGroup
	for i, db := range c.pools {
		wg.Go(func() {
			start := time.Now()
			var writable bool
			state := "read-only"
			if err := db.QueryRowContext(ctx, writableSQL).Scan(&writable); err != nil {
				state = "unavailable"
			} else if writable {
				state = "writable"
			}
			results[i] = result{state, time.Since(start)}
		})
	}
	wg.Wait()
	count := 0
	c.mu.Lock()
	for i, r := range results {
		c.monitor.Record(i, r.state, r.elapsed)
		if r.state == "writable" {
			count++
			d.db = c.pools[i]
		}
	}
	if count == 0 {
		d.err = ErrNoPrimary
	}
	if count > 1 {
		d.db = nil
		d.err = ErrMultiplePrimaries
	}
	if d.db != nil {
		if c.previous != nil && c.previous != d.db {
			c.switches++
		}
		c.previous = d.db
	}
	c.last, c.checking = d, nil
	d.expires = time.Now().Add(c.cfg.RefreshInterval)
	close(d.done)
	c.mu.Unlock()
}

// Transaction calls work at most once, on a verified writable transaction.
// Only connection setup and role verification can trigger one new selection.
// The callback must use tx for all statements and leave commit to Cluster.
func (c *Cluster) Transaction(ctx context.Context, work func(*sql.Tx) error) error {
	if work == nil {
		return errors.New("postgres: nil transaction callback")
	}
	var failed *discovery
	for {
		d, err := c.selectPrimary(ctx, failed, false)
		if err != nil {
			return err
		}
		tx, release, err := c.begin(ctx, d.db)
		if err == nil {
			defer release()
			defer tx.Rollback()
			if err = ctx.Err(); err != nil {
				return err
			}
			if err = work(tx); err != nil {
				return err
			}
			if err = tx.Commit(); err != nil {
				c.unconfirmed.Add(1)
				return fmt.Errorf("%w: %w", ErrCommitUnconfirmed, err)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if failed != nil {
			return err
		}
		failed = d
	}
}

func (c *Cluster) begin(ctx context.Context, db *sql.DB) (*sql.Tx, context.CancelFunc, error) {
	// BeginTx retains its context through commit. Disarm the setup timer
	// before returning so a long callback keeps the caller's own deadline.
	lifetime, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(c.cfg.ProbeTimeout, cancel)
	tx, err := db.BeginTx(lifetime, nil)
	var writable bool
	if err == nil {
		err = tx.QueryRowContext(lifetime, writableSQL).Scan(&writable)
	}
	if !timer.Stop() {
		err = context.DeadlineExceeded
	}
	if err == nil && writable {
		// A concurrent readiness check may have changed the selection while
		// BeginTx was waiting for a connection. Discard that transaction.
		c.mu.Lock()
		current := c.last
		c.mu.Unlock()
		if current.db == db {
			return tx, cancel, nil
		}
		err = current.err
	}
	if tx != nil {
		_ = tx.Rollback()
	}
	cancel()
	if err == nil {
		err = ErrNoPrimary
	}
	return nil, nil, err
}
