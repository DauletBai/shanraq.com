# HTTP security

For JetHTTP, configure [authentication and per-action permissions](jethttp.md#access-control-and-request-data)
and enforce the [proxy contract](jethttp.md#proxy-contract). The browser and
`net/http` middleware below does not wrap a JetHTTP action automatically.

New applications use [shanraq.Run](production.md) to wrap the mux with
`security.Policy` inside the HTTP monitor. The policy targets a same-origin browser application with local
assets. The monitor assigns a request ID to rejected requests and records
their status. Existing applications can opt in by editing their route setup.

```go
return monitor.HTTP(security.Protect(mux))
```

Import `shanraq.com/security`. The middleware passes through the original
request and response writer, including streaming interfaces. It sets
defaults before calling the handler. An explicit application header
can override them. Review such overrides with the corresponding route.

**Generated demo CRUD routes are public in development.** The starter
omits them in production. Decide which endpoints require
[authentication and permissions](auth.md) before exposing them. Apply
[rate limits](ratelimit.md) to sensitive actions and keep administration
endpoints on a restricted listener.

## Browser requests

Shanraq uses Go's [CrossOriginProtection](https://pkg.go.dev/net/http#CrossOriginProtection)
for methods other than GET, HEAD and OPTIONS. Keep these three methods
free of business mutations. Requests identified as cross-origin writes
receive HTTP 403 and a generic JSON error. Duplicate or empty Origin
or Sec-Fetch-Site fields on writes are rejected. Clients that send
neither field can still call the API. Browser metadata cannot establish
a caller's identity. No cross-origin permissions are granted by default.

Session endpoints also require exactly one `X-Shanraq-Request: 1` field on
writes. Secure, HTTP-only session cookies and the session guard continue
to apply independently of the outer middleware. Keep credentials out of
URLs and logs. Use TLS for authenticated traffic.

## Response headers

| Policy | Default behavior |
| --- | --- |
| Content-Security-Policy | Same-origin resources and form actions, no base URL overrides, plugins or framing |
| X-Frame-Options | DENY |
| X-Content-Type-Options | nosniff |
| Referrer-Policy | no-referrer |
| Permissions-Policy | Camera, microphone and geolocation disabled |
| Cross-Origin-Resource-Policy | same-origin |

Keep JavaScript and CSS in external files under the public asset tree.
Inline scripts, HTML event attributes and inline styles are blocked by
the default HTML policy. For animated SVGs served by `security.Static`,
a separate sandboxed policy allows embedded styles and blocks scripts
and external resources. See the [OWASP HTTP header guide](https://cheatsheetseries.owasp.org/cheatsheets/HTTP_Headers_Cheat_Sheet.html)
for deployment considerations.

The public response cache accepts the fixed defaults and preserves
explicit policies from the current request. A custom response policy
can make a cache miss ineligible for storage. Session responses, policy
denials and `shanraq.WriteError` responses use `Cache-Control: no-store`.
Do not mark personalized responses public.

## Deployment

Without configuration the default middleware accepts any host and leaves HSTS unset.
The production starter requires an explicit host list. For a
fixed public origin, use an explicit policy in place of `security.Protect`.

```go
policy := security.Policy{
    AllowedHosts: []string{"app.example.com"},
    HSTSMaxAge:   time.Hour,
}
return monitor.HTTP(policy.Wrap(mux))
```

AllowedHosts compares the request's Host with literal entries, including
any port. It ignores case and accepts no wildcard patterns. A mismatch
returns 421. List the hosts used by health probes as well. Forwarding
headers never select the host or enable HSTS.

Only configure [HSTS](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Strict-Transport-Security)
after verifying HTTPS for the host. The duration must be a nonnegative
whole number of seconds. A positive value emits max-age on direct TLS
requests to accepted hosts. Subdomains and preloading require a separate
deployment decision. When a reverse proxy terminates TLS, configure
redirects and HSTS there, preserve the intended Host and restrict access
to the backend. `shanraq.ListenAndServe` serves plain HTTP.

## Limits and static files

`shanraq.NewServer(h)` and `shanraq.ListenAndServe` configure a 64 KiB
MaxHeaderBytes value, a 5 second header deadline, 15 second read timeout,
30 second write timeout and 90 second idle timeout. Customize the returned
server before serving long streams. `shanraq.Serve` uses the caller's
server settings. These transport settings are independent of middleware.

Set body limits per endpoint. Generated resources use a 1 MiB JSON limit.
`shanraq.Decode` requires exactly one JSON Content-Type header, accepts
media type parameters and rejects trailing values and unknown fields.
Use `http.MaxBytesReader` for custom request formats.

```go
mux.Handle("GET /static/", http.StripPrefix("/static/", security.Static(public)))
```

Publish only trusted regular files through a dedicated filesystem such
as an embedded public directory. The handler accepts GET and HEAD, serves
ranges and refuses directories, dot-prefixed paths and non-seekable files.
The filesystem must confine symlinks. Keep templates, secrets and user
uploads outside this tree. Use [storage](storage.md) for uploaded content.

When given an `embed.FS` directly, `security.Static` computes a SHA-256
ETag on demand and keeps just the validator per file. Browsers can send
`If-None-Match` to receive a bodyless 304 for unchanged content. The
handler preserves caller-supplied ETags and cache policy. If middleware
transforms a response, it must manage validators for each encoding.
Other filesystems may change, so the handler relies on their modification
times and any validators you supply.

## Verification

Run `go test -race ./security ./auth ./cmd/shnrq ./cmd/site` for the
middleware, TLS, sessions, generated starter and site tests. The regular
`make check` job includes these on every push and pull request.
Run `make bench` to compare the Bare and Protected handler cases.
