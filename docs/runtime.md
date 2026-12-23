# Runtime packages

## PostgreSQL

Create the `shanraq` schema and apply the required [runtime migrations](../postgres/migrations/)
in order to an isolated database. Check dependencies before enabling optional
packages. Bind secrets and database pools in the application.
The [integration test](../scripts/test-postgres.sh) uses a temporary cluster.

See [pool configuration](postgres.md), [authentication](auth.md),
[private notifications](notifications.md), [cache](cache.md),
[queue](../queue/), [scheduler](../scheduler/) and [distributed delivery](distributed.md).
