# Observability

Use `observe.New(observe.Options{})` to allocate a monitor for an application.
Pass `monitor.Middleware` to the action server or wrap the compiled website
handler with `monitor.Measure`. Use `monitor.Snapshot()` for process totals.
See [tests](../observe/observe_test.go) for both paths.

## Metrics

Register `monitor.Metrics` on a separate protected `web.Routes` instance
with `admin.Handle("GET /metrics", monitor.Metrics)`. Restrict access at
the network boundary. Monitor service availability separately.

## Cluster reports

The [cluster package](../observe/cluster/) provides deployment diagnostics.
Compare database waits with request latency over the same interval.
