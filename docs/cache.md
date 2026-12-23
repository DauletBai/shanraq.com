# Caching

## Public JSON on JetHTTP

Wrap only a GET action whose result is safe for every anonymous reader.

```go
cached := cache.PublicJSON(c, "catalog.example.v1", cache.HTTPOptions{
    TTL: 10 * time.Second,
    Tags: []string{"catalog"},
})(listProducts)
```

Choose a unique scope for each application, host and representation version.
The key includes the path, query, accepted media, language and user agent.
Authenticated reads and requests marked `NoCache` bypass this middleware.
Only successful bounded JSON responses are stored. Never embed personalized
data or request IDs in the cached body. Invalidate the tag after a write.

## Choose a store

Create one cache at application startup and pass it to handlers and services.

```go
c := cache.NewMemory(1000)
```

The memory store evicts the least recently used entry when it reaches the
entry limit. Size the limit for the expected payloads. The byte size depends on the stored values. Each process has
its own contents.

For a persistent store shared by application processes, use
`c := cache.NewPostgres(db)`. Supply an open `*sql.DB` from the application.
Shanraq does not register a driver or close the pool. Apply
[the cache migration](../postgres/migrations/000000_runtime_cache.up.sql).
The same SQL is available as
`postgres.CacheSQL` for an existing `shanraq` schema. The database clock
determines expiry. Positive lifetimes round up to the nearest microsecond.

Both stores ignore expired entries immediately. To reclaim space, run one
cleanup loop per store with the application's shutdown context. It runs
immediately, then on each tick, and returns on cancellation or the first
error. Supervise it like any other background task.

```go
go func() {
    if err := c.RunCleanup(ctx, time.Minute); err != nil && ctx.Err() == nil {
        slog.Error("cache cleanup stopped", "error", err)
    }
}()
```

For manual cleanup, `removed, err := c.Prune(ctx)` returns the number of
expired entries removed. Constructors start no goroutines.

## Cache a typed query result

Include every input that can change the result in the key. This example uses
a parameterized query and separates counts by minimum price. A tiyn is one
hundredth of a Kazakhstani tenge (KZT).

```go
func countProducts(ctx context.Context, db *sql.DB, c *cache.Cache, minTiyn int64) (int64, error) {
    key := fmt.Sprintf("products:v1:count:%d", minTiyn)
    return cache.Remember(ctx, c, key, time.Minute,
        func(ctx context.Context) (int64, error) {
            var n int64
            err := db.QueryRowContext(ctx,
                "SELECT count(*) FROM products WHERE price_tiyn >= $1",
                minTiyn).Scan(&n)
            return n, err
        }, "products")
}
```

Include tenant, locale, user and permission scope when relevant. Use a new
key version when changing the representation. Keys and tags must be nonblank
UTF-8 strings of at most 512 bytes without NUL. Tags match exactly.

For explicit reads and writes, use `cache.Set(ctx, c, key, value, ttl, tags...)`
and `value, found, err := cache.Get[Product](ctx, c, key)`. Always check
the error before treating a result as a miss. Both stores use
`encoding/json/v2`. Choose types that round-trip through JSON. Each caller
gets a separate decoded value. A write replaces the previous tags and TTL.

## Concurrent loads and invalidation

Use one type, loader, TTL and tag set per key. Concurrent callers of
`Remember` on the same cache share one load and its outcome. The first
caller's context controls the work. Other callers may cancel their own
wait. Loader errors are never stored. Avoid recursively requesting the
same key from its loader.

After a successful write transaction commits, check the error from
`c.Delete(ctx, key)` for one typed value or
`c.Invalidate(ctx, "products", "sales")` for any entry with either tag.
Use the same tag for related query results and HTTP responses. A successful
mutation prevents an older matching load on this instance from writing
back. Callers already waiting on that load can still receive its result.

PostgreSQL shares stored entries and deletions across instances. Each
instance coordinates its own in-flight loads. A different process can
finish a stale load after invalidation. Use versioned keys tied to committed
data for stronger consistency. Cache invalidation and business writes are
separate operations. Plan for a failed invalidation and bound staleness with
a positive TTL. Never use cached values as the sole authorization check.
