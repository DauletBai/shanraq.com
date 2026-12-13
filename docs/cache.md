# Caching

Run `go run ./examples/cache` and open [localhost:8083](http://localhost:8083/).
The [demo](../examples/cache/) uses a simulated sales query. The first request
runs the query and renders JSON. A second request within ten seconds reuses
the HTTP response. After ten seconds the handler runs again and can reuse
the query result for the rest of its one-minute lifetime. **Clear tag**
invalidates both entries.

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
Shanraq does not register a driver or close the pool. New projects include
[the cache migration](../postgres/migrations/000000_runtime_cache.up.sql).
For an older application, copy this file into `migrations/` and follow
[the migration instructions](runtime.md). The same SQL is available as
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

## Public HTTP responses

```go
responses := cache.HTTP(c, cache.HTTPOptions{
    TTL: 10 * time.Second, Tags: []string{"products"}, MaxBytes: 256 << 10,
})
mux.Handle("GET /products/count", responses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
    n, err := countProducts(r.Context(), db, c, 0)
    if err != nil {
        shanraq.WriteError(w, r, err)
        return
    }
    w.Header().Set("Cache-Control", "public")
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprint(w, n)
})))
```

Use this middleware only for public representations. Run access checks and
request logging outside the cache. A hit skips the wrapped handler. The
middleware implements a narrow subset of [HTTP caching](https://www.rfc-editor.org/rfc/rfc9111.html).

- Only bodyless GET requests are eligible. Authorization, cookies, cache
  directives, upgrade, conditional and range requests bypass the cache.
- Keys include TLS, host, request URI with query, Accept, Accept-Language
  and Accept-Encoding. Set Vary correctly for downstream clients. Other
  Vary fields and `Vary: *` disable storage.
- A response must have status 200 and exactly `Cache-Control: public`.
  The middleware allows only selected representation headers. Cookies,
  custom headers, extra cache directives, explicit flushes and bodies over
  the configured limit (default 1 MiB) prevent reuse. Keep streaming and
  personalized endpoints outside this middleware.
- `X-Cache: MISS` indicates that the handler ran on an eligible request.
  The response may still be ineligible for storage. A replay includes
  `X-Cache: HIT` and `Age`. On a cache read error the handler serves the
  request directly. A failed cache write leaves the original response intact.
- The TTL and tag invalidation apply to Shanraq's store. They cannot evict
  copies in browsers or proxies. Invalidate affected tags explicitly after
  updates. Choose a new URL or clear old entries when changing a public
  route's visibility.
