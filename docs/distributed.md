# Distributed systems

Use `shanraq.com/distributed` when multiple Go processes share a PostgreSQL
database. Each application owns its pools, authentication and shutdown
context. All framework code uses the Go standard library.

| Goal | API |
| --- | --- |
| Commit a database change and its event together | `Publish` inside a transaction |
| Recognize a retried command | `Once` with a scope, key and input |
| Run a short operation on one replica at a time | `TryRun` |
| Share one ordered stream among workers | `Subscribe` with the same group name |
| Deliver to every running server | One stable group per replica with `Forward` |
| Check backlog and reclaim processed rows | `Lag` and `Prune` |

## Installation

New applications include [the migration](../postgres/migrations/000000_runtime_distributed.up.sql).
For an older project copy it into the application's migrations directory as
`000000_runtime_distributed.up.sql`. Keep previously applied files unchanged.
Review the output of `shnrq migrate` and apply it using the normal
[PostgreSQL workflow](runtime.md#postgresql). Use a shared writable database
and the default read committed isolation level.

The examples assume an application-owned `*sql.DB` named `db` and a
cancellable context named `ctx`. Topics, consumer groups, operation scopes
and lock names use 1 to 128 ASCII characters. Start with a letter or digit.
The remaining characters can also include dots, colons, underscores and
hyphens. Derive names from trusted application identities.

## Commit a command once

In a generated shop, take the idempotency key from the caller, authorize
the request and validate the product first. Include the tenant, actor and
operation version in the server-defined scope. Include every meaningful
argument in the input fingerprint.

```go
applied, err := distributed.Once(ctx, db, "shop7.user9.create-product.v1", key, input,
    func(tx *sql.Tx) error {
        store := products.Postgres{DB: tx}
        product, err := store.Create(ctx, input)
        if err != nil {
            return err
        }
        _, err = distributed.Publish(ctx, tx, "shop7.products", product.ID)
        return err
    })
```

The key must be nonempty UTF-8 text of at most 256 bytes with no NUL.
A deterministic JSON encoding of the input is hashed with SHA-256. Concurrent
requests with one scope and key contend on a database uniqueness constraint.

| Result | Meaning |
| --- | --- |
| `true, nil` | The transaction committed. |
| `false, nil` | The same key and input already committed. |
| `false, distributed.ErrConflict` | The key was used with different input. |
| Other error | Check the error and retry transient failures with the same key. |

A callback failure rolls back its writes, the event and the key. If the
connection fails during commit, the caller may be unable to tell whether
the transaction committed. Reuse the same key to resolve a retry. Save
any result that must be returned on replay in the same transaction.

For [primary discovery](postgres.md#primary-discovery), replace
`distributed.Once(ctx, db, ...)` with
`distributed.OnceOnCluster(ctx, cluster, ...)`. Both use the same
operation key table and fingerprint. On `postgres.ErrCommitUnconfirmed`,
verify the authoritative database has the required commit history before
retrying with the original key and input. An asynchronous standby can be
missing both the key and the write. Keep external actions outside the
transaction and use durable events for delivery.
`Once` records the fingerprint only. Keep keys for the entire retry
window. They have no automatic expiration. After a key is removed its
request can run again.

If the caller already owns the transaction, call `Publish` directly with
that `*sql.Tx` and return every error to the owner. A sequence returned
before commit is provisional. Avoid network side effects inside database
transactions. Use the outbox or [job queue](runtime.md) to defer them.

## Consume an ordered stream

```go
sub, err := distributed.Subscribe(ctx, db, "shop7.products", "search.v1", distributed.Earliest)
if err != nil {
    return err
}
return sub.Run(ctx, distributed.Options{}, func(ctx context.Context, tx *sql.Tx, e distributed.Event) error {
    var id int64
    if err := json.Unmarshal(e.Payload, &id); err != nil {
        return err
    }
    _, err := tx.ExecContext(ctx,
        "INSERT INTO search_pending(product_id) VALUES ($1) ON CONFLICT DO NOTHING", id)
    return err
})
```

This example uses `encoding/json/v2` and an application-owned
`search_pending` table with a unique product ID. Use the supplied transaction
for all database writes. The handler's writes and its cursor advance commit
together. Each group locks its own cursor row while processing one event.
Other groups advance independently. For a single attempt use `sub.Next`.
It returns `false, nil` if caught up. A missing expected row returns
`distributed.ErrGap` and leaves the position unchanged.

`Earliest` starts with the oldest retained event. `Latest` starts after the
current head. These choices apply only to a new group. Reopening an existing
group always resumes its committed position. Give a rebuilt projection a new
group name if it should replay retained data.

Each topic has a transactional counter. A writer holds the stream row until
commit or rollback so a second writer cannot commit a higher sequence first.
Keep transactions short and publish near the end. For multiple topics in one
transaction acquire them in a consistent order. There is no global order
across topics. Partition independent workloads by topic to reduce contention.

`Run` starts by reading the backlog. It polls every five seconds by default
and gives each attempt a 30-second context. Set `Poll` and `Timeout` to
override these values. Handlers must respect cancellation. After an error
or panic the loop retries the same position with exponential backoff from
250 ms to 30 seconds. A permanently failing event blocks that group. Inspect
the event, correct the handler or data and restart the loop. Cancellation
returns the context error.

## Wake up with LISTEN and NOTIFY

Polling alone works with the application's `database/sql` pool. For lower
latency, pass a separate session-capable `ListenDB` and a driver-specific
`Wait` callback. The bridge uses [sql.Conn.Raw](https://pkg.go.dev/database/sql#Conn.Raw)
and reserves one connection per listener. The callback waits for one
notification, respects cancellation and releases all references before
returning. For an application already using pgx stdlib, import
`github.com/jackc/pgx/v5/stdlib` in that application and use this adapter.

```go
opts := distributed.Options{
    ListenDB: listenerPool,
    Wait: func(ctx context.Context, raw any) error {
        conn, ok := raw.(*stdlib.Conn)
        if !ok {
            return errors.New("expected a pgx stdlib connection")
        }
        _, err := conn.Conn().WaitForNotification(ctx)
        return err
    },
}
return sub.Run(ctx, opts, handle)
```

Use a dedicated session or a session-pooling proxy for listeners. Reserve
enough pool capacity for all active loops. The framework commits
[LISTEN](https://www.postgresql.org/docs/16/sql-listen.html) before asking the worker to
check for missed events. [NOTIFY](https://www.postgresql.org/docs/16/sql-notify.html)
carries an empty payload on a channel derived from the topic. Notifications
can coalesce. The persisted stream determines delivery. When the listener
disconnects, polling continues and the loop reconnects automatically.

## Broadcast to each server

Give each server a stable group, such as `web.1` or `web.2`. If both use
`web.1`, only one will handle each event. Avoid new group names on every
restart because abandoned groups can hold back cleanup.

```go
products := hub.Channel("shop7.products", sessions.StreamAccess("shop7.products.read"))
mux.Handle("GET /events/products", products.SSE())
mux.Handle("GET /ws/products", products.WebSocket(nil))
sub, err := distributed.Subscribe(ctx, db, "shop7.products", nodeID, distributed.Latest)
if err != nil {
    return err
}
return sub.Run(ctx, distributed.Options{}, distributed.Forward(products))
```

Run the consumer alongside your HTTP server. The local [real-time channel](realtime.md)
delivers the full event under `message.data`. The inner `sequence` is a
decimal string to preserve 64-bit values in browsers. Its pair with `topic`
identifies an event across retries. Keep the entire event within the channel's
configured size limit. Publish small invalidations and fetch authorized data
from your API when possible.

External delivery is **at least once**. A process can broadcast and fail
before committing its cursor. Deduplicate downstream by topic and sequence.
A committed group position records a successful local publication. It does
not confirm delivery to every browser. Browser replay buffers remain
process-local. Reload a snapshot on a real-time reset.

## Exclusive work and retention

```go
ran, err := distributed.TryRun(ctx, db, "shop7.rollup", func(tx *sql.Tx) error {
    return rebuildRollup(ctx, tx)
})
```

A busy [transaction advisory lock](https://www.postgresql.org/docs/16/explicit-locking.html#ADVISORY-LOCKS)
returns `false, nil`. The lock is released at transaction end. A subsequent
caller can run the work again. For a unique scheduled slot, use a stable
idempotency key or the scheduler's job key.

Monitor `sub.Lag(ctx)` for each group. Call
`distributed.Prune(ctx, db, "shop7.products", 1000, 500)` to remove at most
500 acknowledged events while retaining the newest 1000. The slowest group's
cursor limits deletion. A topic with no groups is kept intact. The batch
limit must be 1 through 10000. Cleanup is explicit. Before retiring a group,
stop its workers and confirm its saved position is no longer needed.

## Exercise recovery

Run `make test-distributed` from the framework checkout with the PostgreSQL
server tools on PATH. The [integration suite](../scripts/distributed_test.go.tmpl)
uses a temporary application, a private PostgreSQL cluster and the race
detector. Only this disposable module imports the test driver. It checks
concurrent commands, rollback, lock contention, ordered consumption, replay,
a worker crash, listener recovery, retention and a database restart.
