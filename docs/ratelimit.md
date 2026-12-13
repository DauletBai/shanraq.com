# Rate limits

Run `go run ./examples/ratelimit` and open [localhost:8084](http://localhost:8084/).
Select **Send 8 requests**. On a fresh quota, the first five succeed and three
receive HTTP 429. Try Sam's second key in **User** mode, then in **API key**
mode. The [demo](../examples/ratelimit/) creates disposable bearer tokens
at startup. They only access the local demo's empty response.

## Start with one route

Create one limiter during startup and pass it to the routes that share it.

```go
limits := ratelimit.NewMemory(10_000)
policy := ratelimit.Policy{Name: "search", Every: 2 * time.Second, Burst: 5}
mux.Handle("GET /search", limits.HTTP(policy, ratelimit.ByIP)(search))
```

The bucket starts full. Each accepted request consumes one unit. The bucket
recovers one unit every two seconds, up to five. From empty it takes ten
seconds to refill. Rejected requests leave the refill schedule unchanged.
This policy permits short bursts and sustains an average of 30 requests per
minute. It does not impose a strict cap in each rolling minute.

Use a nonblank policy name, a positive burst and a positive interval in
whole microseconds. The full refill duration must fit a Go `time.Duration`.
The HTTP constructor checks these settings at startup. The policy name,
interval, burst and identity together determine the quota. Reusing the same
settings across routes shares a limit. Changing a setting starts a fresh
quota. Use separate names for applications sharing a database.

## Choose an identity

| Key function | Source | Placement |
| --- | --- | --- |
| `ByIP` | Direct peer from `RemoteAddr`, with the port removed and IPv4-mapped addresses normalized | Before expensive work |
| `ByUser` | Verified `auth.Subject` shared across sessions and tokens for that subject | After `sessions.Require` or `auth.Require` |
| `ByAPIKey` | Digest of the bearer token verified by `auth.Require` | After bearer authentication |

`ByIP` ignores forwarding headers. If a reverse proxy terminates connections,
the direct peer is the proxy. To use a forwarded address, first validate the
proxy and normalize its trusted client address in application middleware.
Use a custom `ratelimit.KeyFunc` for that address or for an external API key
service. Return a stable, namespaced identifier from verified request context.
Never accept a raw client-supplied key ID as proof of identity.

For a browser route, check access before charging the account.

```go
mux.Handle("GET /reports", shanraq.Chain(reports,
    sessions.Require("reports:read"),
    limits.HTTP(ratelimit.Policy{
        Name: "reports", Every: time.Second, Burst: 10,
    }, ratelimit.ByUser),
))
```

For an API, combine a coarse per-peer limit with a per-token limit. This
example assumes an existing `auth.Tokens` named `tokens`.

```go
peer := ratelimit.Policy{Name: "api-peer", Every: 50 * time.Millisecond, Burst: 60}
key := ratelimit.Policy{Name: "api-key", Every: time.Second, Burst: 5}
mux.Handle("GET /api/reports", shanraq.Chain(reports,
    limits.HTTP(peer, ratelimit.ByIP),
    auth.Require(tokens.Lookup, "reports:read"),
    limits.HTTP(key, ratelimit.ByAPIKey),
))
```

Middleware runs in the listed order. Each limiter charges an accepted
attempt even if a later stage refuses it. Put a limiter before
[HTTP caching](cache.md) to count cache hits. For login and recovery, keep
the [account service's built-in controls](auth.md) and add an outer IP limit
where appropriate. Tune the example settings for shared networks and the
cost of each operation.

## Handle refusals

| HTTP status | JSON error | Meaning |
| --- | --- | --- |
| 403 | `rate_limit_identity_required` | The key function could not identify the caller. Check middleware order. |
| 429 | `rate_limited` | The quota is exhausted. Wait for the delay in `Retry-After`. |
| 503 | `rate_limit_unavailable` | Storage failed or the memory store could not allocate another identity. |

The limiter sets `Cache-Control: no-store` on its errors. For
[HTTP 429](https://www.rfc-editor.org/rfc/rfc6585#section-4),
[Retry-After](https://www.rfc-editor.org/rfc/rfc9110#section-10.2.3)
rounds the wait up to a whole number of seconds. Another request sharing
the quota may consume the next unit first.

For jobs or custom response formats, call
`decision, err := limits.Allow(ctx, policy, "tenant:"+tenantID)`.
Handle the error first. Check `decision.Allowed` and use
`decision.Remaining` or `decision.RetryAfter` as appropriate. Calling
`Allow` consumes a unit on success. Avoid charging the same request twice.

## Choose a store

**Memory.** Each process tracks its own quotas. The constructor takes the
maximum number of policy and identity pairs. The limiter reclaims a full
bucket when space is needed. If every bucket is active, a new identity
receives `ratelimit.ErrCapacity`. Existing limits remain intact. Budget for
the number of distinct identities during the longest refill period.

**PostgreSQL.** Use `limits := ratelimit.NewPostgres(db)` with an open
application-owned `*sql.DB`. New projects include the
[rate limit migration](../postgres/migrations/000000_runtime_ratelimit.up.sql).
Copy that file into an existing application's migrations directory and
follow the [migration guide](runtime.md). The SQL is also available as
`postgres.RateLimitSQL` for an existing `shanraq` schema.

Processes using the same database share the quota. Each check makes one
database call. A conditional upsert serializes attempts for the same key
and uses the database clock. Each row stores a SHA-256 digest and a refill
timestamp. Protect the table as application data. Hashes of predictable
identities such as IP addresses can still be linked to their inputs.

Schedule `removed, err := limits.Prune(ctx)` periodically from one worker
and monitor errors. Cleanup removes fully replenished entries only.
Refill works independently of cleanup. Neither store starts a background
goroutine. For high traffic, place a coarse memory limit before the shared
limit to bound traffic reaching the database.
