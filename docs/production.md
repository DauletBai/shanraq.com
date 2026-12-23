# Deployment checklist

The site runs the JetHTTP web profile. Build its binary and embedded
templates, examples and assets from the same checkout used for local testing.
The generated application uses the action profile. Check its host and
request limits separately. For a [WebSocket feed](websocket.md), configure
a separate upstream for the upgrade route.

```sh
go build -o bin/site ./cmd/site
APP_ENV=production HTTP_ALLOWED_HOSTS=shanraq.com ./bin/site -check
```

Use a private listener behind a TLS proxy. Set `HTTP_ADDR` and list the
exact upstream authorities in `HTTP_ALLOWED_HOSTS`. Check the
[profile limits](jethttp.md#proxy-contract). For browser requests the proxy
must send HTTP/1.1 with a single Host, no duplicate headers and a known
length for request bodies. Review origin handling for writes.

Verify `/healthz`, `/readyz`, static assets, sitemap, module discovery,
store, forms, metrics access and shutdown on staging. Check current proxy
rules and keep the previous binary and configuration available for rollback.
Test [browser sessions](auth.md#browser-sessions) over HTTPS with your proxy.
Test [WebSocket feeds](websocket.md) on a dedicated private listener behind
a TLS proxy. The sample feed serves synthetic data only. Review per-tenant
authorization, proxy timeouts and delivery semantics before rollout.
The S3 backend and CLI rollout commands are outside this build.
