# Rate limits

## JetHTTP

Share one limiter per process. Use an authenticated listener and pass
`limits.BySubject(policy)` to `shnrq.New` after any permission checks.
The key comes from the verified subject. The middleware rejects missing
identity with 403, an exhausted bucket with 429 and a numeric `Retry-After`,
and unavailable storage with 503. For multiple processes use the shared
PostgreSQL store.

```go
limits := ratelimit.NewMemory(10_000)
policy := ratelimit.Policy{Name: "reports", Every: 2 * time.Second, Burst: 5}
srv, err := shnrq.New(cfg, routes, limits.BySubject(policy))
```
