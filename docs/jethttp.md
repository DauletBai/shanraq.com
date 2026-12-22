# JetHTTP IV · JSON over HTTP/1.1

JetHTTP is a Shanraq research server for local experiments. Its parser and
router have no imports. Its TCP package uses Go's standard library without
net/http or ServeMux. It never hands a connection to another parser. These
packages live under `internal/` and cannot be imported from another module.
Shanraq applications and the documentation site continue to use the
existing transports. No setting switches production traffic to JetHTTP.

[Experiment and raw data](benchmarks/jethttp-iv/README.md) ·
[Listener](../internal/jethttp/tcp/) ·
[Parser and router](../internal/jethttp/) ·
[Benchmark application](../scripts/perf/crud/server.go.tmpl)

## Try an action

Run the [executable example](../internal/jethttp/tcp/resource_test.go)
from this checkout with `go test -v ./internal/jethttp/tcp -run ExampleResource`.
The following complete example provides a loopback-only lookup. Save it
under a temporary directory inside this module. Run it with Go 1.27.5.

```go
package main

import (
    "context"
    "log"
    "net"
    "time"

    "shanraq.com/internal/jethttp/tcp"
)

func main() {
    books := tcp.Resource{
        Get: func(ctx context.Context, in tcp.Input) tcp.Reply {
            if string(in.Param) != "42" {
                return tcp.JSON(404, "missing book")
            }
            return tcp.JSON(200, struct {
                Title string `json:"title"`
            }{"A short history of Go"})
        },
    }
    s, err := tcp.NewPollingAPI("example.test", time.Second, books.Routes("/books"))
    if err != nil {
        log.Fatal(err)
    }
    ln, err := net.Listen("tcp4", "127.0.0.1:18082")
    if err != nil {
        log.Fatal(err)
    }
    log.Fatal(s.Serve(ln))
}
```

Try `curl --http1.1 -i -H 'Host: example.test' http://127.0.0.1:18082/books/42`.
Stop the example with Ctrl+C. An embedding program should call `s.Close()`
on shutdown. It cancels active connections and closes sockets. Actions
must observe cancellation themselves. A disconnected client is detected
on I/O. A timeout response cannot undo a completed mutation.

## Routes, input and replies

|Resource field|Method|Example path|
|---|---|---|
|List|GET, HEAD|/books|
|Create|POST|/books|
|Get|GET, HEAD|/books/42|
|Replace|PUT|/books/42|
|Patch|PATCH|/books/42|
|Delete|DELETE|/books/42|

Only populated actions are registered. Individual `tcp.Endpoint` entries
accept a literal path or a final named parameter. Literal routes win over
parameters. Duplicate registrations fail at startup. Middleware functions
wrap actions once at registration, outermost first. They can return early
or pass a derived context to the next action.

* Use `in.Decode(&book)` with a typed struct. Go JSON v2 rejects unknown
  struct fields, duplicate names and trailing values. Check required
  fields, lengths and business constraints separately. PATCH should
  distinguish omitted values from zero values.
* The body and ID are owned. `in.Param` borrows the receive buffer. Copy
  it before retaining it. Use `tcp.RequestID(ctx)` to correlate downstream
  work. The server supplies a fresh response ID.
* Return `tcp.JSON(status, value)` for 200, 201, 400, 404, 409 or 422,
  or `tcp.Reply{Status: 204}` for an empty reply. Internal errors, invalid
  replies and panics yield a generic 500. Unavailable work yields 503.
  HEAD runs the read action without sending the body. Keep reads idempotent.

## Which context should I use?

`NewAPI` starts a normal Go timeout at dispatch. Use this default for
database calls, RPCs, middleware reading arbitrary values and handlers
waiting on `ctx.Done()`. `NewPollingAPI` is an explicit alternative for
short synchronous operations. Both listeners use a fresh context per
request. Neither reuses IDs, timers or contexts between requests.

The deferred implementation computes an absolute deadline at entry,
bounded by the parent deadline. It checks the parent and the clock on
`Err()`. Reading the request ID or the deadline needs no timer. Waiting
on `Done()`, deriving a cancelable child or reading an unrelated value
materializes a standard context with the original deadline. Returning
cancels outstanding work. Late observers still see cancellation.
If both the parent and the deadline have expired before the first
observation, the parent can determine the cause. Use the eager default
if the exact order matters.

In the local scope microbenchmark, polling dropped from 304 to 112 B/op
and from 5 to 2 allocations. Subscribing to Done increased the cost from
416 to 496 B/op and from 6 to 7 allocations. These figures exclude the
handler, the network and the generated request ID.

## Protocol boundary

Use controlled local traffic only. The listener caps concurrent sockets
at 512. It accepts a single configured DNS-style Host without a port,
canonical header names and spacing, and simple ASCII path segments.
The header budget is 2,048 bytes. POST, PUT and PATCH require
`Content-Type: application/json` and one decimal Content-Length of
1–65,536 bytes without leading zeros. GET, HEAD and DELETE accept no
body framing. Responses are capped at 65,536 bytes. Malformed framing
closes the connection. Invalid JSON syntax yields 400, wrong hosts 421,
unknown paths 404 and method mismatches 405 with Allow.

There is no authentication, TLS termination, chunked upload, upgrade,
HTTP/2, streaming response or fallback in this profile. Do not expose it
as a public application listener. For ordinary services see
[production guidance](production.md).
