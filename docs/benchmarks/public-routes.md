# Public JSON routes and the Fiber comparison

16 December 2026 · Go 1.27.5 · Apple M2 · darwin/arm64

Use `readhttp.PublicMux` for small, public GET and HEAD responses where the
only inputs are a context and an optional final path value. The experimental
loopback server can then avoid constructing a mutable request on repeated
connections. The ordinary Shanraq router still supports the full
`http.Handler` contract.

The tables show one framework in three configurations. **Shanraq** uses
the default Go HTTP server, `readhttp.Server` runs the same handlers on a
restricted loopback server, and `readhttp.PublicMux` adds a specialized
router to that loopback server. The JSON files keep their original keys.

## Example

```go
package main

import (
    "context"
    "log"
    "net"

    "shanraq.com"
    "shanraq.com/readhttp"
)

type Product struct {
    ID string `json:"id"`
}

func main() {
    routes := &readhttp.PublicMux{OnError: shanraq.WriteError}
    readhttp.GetJSON(routes, "/products/{id}", func(ctx context.Context, id string) (Product, error) {
        return Product{ID: id}, nil
    })

    listener, err := net.Listen("tcp", "127.0.0.1:8080")
    if err != nil {
        log.Fatal(err)
    }
    server := &readhttp.Server{Handler: routes}
    log.Fatal(server.Serve(listener))
}
```

Register routes at startup. A literal such as `/products/new` takes
precedence over a parameter. Use `/` for the root only. A literal route
receives an empty string. The parameter belongs to the caller and can be
retained. Request cancellation follows handler return, panic or forced
server close. Bound downstream work with timeouts.

Use the regular stack for authenticated routes, tenant selection, query
filters, request bodies, streaming or decisions based on headers. The experimental server
accepts loopback TCP connections behind a trusted proxy. Direct mounting
does not install Shanraq's host policy or monitoring. Keep any required
middleware in place. A wrapper, even one embedding PublicMux, always
receives the full request and runs normally.

## What we learned from Fiber

The comparison uses the versions pinned by the benchmark. The local
module sources passed `go mod verify`. A Go AST inventory covered 220
non-test files and 177 test files in Fiber, plus 82 non-test files and
89 test files in fasthttp. The detailed review followed the server,
routing, context and JSON paths exercised by the benchmark. Optional
middleware, client code, binding and prefork were outside the timed path.

| Source | Technique | Shanraq decision |
| --- | --- | --- |
| [Fiber router](https://github.com/gofiber/fiber/blob/v3.7.0/router.go) and [bucket filters](https://github.com/gofiber/fiber/blob/v3.7.0/router_filter.go) | Build method and path buckets before serving. Filter larger candidate sets before full matching. | For a deliberately small route grammar, build two maps at registration. Probe the exact path first, then the prefix ending at the final slash. |
| [Fiber path parser](https://github.com/gofiber/fiber/blob/v3.7.0/path.go) and [parameters](https://github.com/gofiber/fiber/blob/v3.7.0/req.go) | A fixed prefix and final parameter have a specialized matcher. Parameter storage is part of the context. | Match scanned canonical paths using buffered bytes. Copy only the matched parameter into an owned Go string. |
| [Fiber context acquisition](https://github.com/gofiber/fiber/blob/v3.7.0/ctx_interface.go), [reset](https://github.com/gofiber/fiber/blob/v3.7.0/ctx.go) and [immutable mode](https://github.com/gofiber/fiber/blob/v3.7.0/app.go) | Reuse request contexts and internal storage. Copying depends on the API and configuration. | Reuse connection buffers. Preserve distinct, cancellable request contexts. No unsafe string conversions or pooled application requests. |
| [Fiber response](https://github.com/gofiber/fiber/blob/v3.7.0/res.go) and [fasthttp body](https://github.com/valyala/fasthttp/blob/v1.78.0/http.go) | JSON goes through the configured encoder and the result becomes the raw response body. | Select a typed writer at registration. Both Shanraq paths share generated, scalar-record and standard JSON encoding. Pooled scratch data stays private until encoding succeeds. |
| [fasthttp server](https://github.com/valyala/fasthttp/blob/v1.78.0/server.go) and [worker pool](https://github.com/valyala/fasthttp/blob/v1.78.0/workerpool.go) | Reuse workers, request state and buffered I/O. Flush decisions account for buffered requests. | Keep the bounded connection loop, existing response framing and connection limits. These tests use persistent connections without pipelining and cannot establish a benefit from pooling workers. |

The first request still goes through `http.ReadRequest`. Only an exact
repeat of the previously admitted public header block qualifies. A partial
read, different headers, cookies, authorization, encoded path, redirect
or unmatched route follows the ordinary parsing or routing path. On a
callback or encoder error the direct path materializes a full request for
`OnError` without invoking the callback a second time. The default emits a
generic 500. No response content or application result is cached.

## Reproduction

Run `make perf-public` on Linux or macOS. It builds Fiber v3.7.0 and
fasthttp v1.78.0 in a temporary comparison module, runs the memory replay
and writes the four-client-count TCP report to `bin/perf/public-scale.json`.
Use `bash scripts/perf/frameworks.sh --public bin/perf/public.json` for
the shorter run after creating `bin/perf`. Local reports mark uncommitted
sources with `-dirty`. The existing release and site comparisons still
require a clean checkout. The public experiment has a separate report
format and does not replace the site's benchmark snapshot.

### Memory replay

The same in-memory connection alternates IDs 42 and 73 and checks every
status and JSON body. Each build serves one lookup route. The test covers
HTTP parsing, routing, encoding, framing and response checks without TCP,
TLS or client scheduling. Each row shows five 350 ms samples with eight
Go processors from the first replay. The Go benchmark rounds allocations
down to whole objects. `make perf-allocations` separately checks the
fractional budget of 1.10 objects per lookup over batches of 1,024.

| Server | Min / median / max ns | B/op | Objects/op |
| --- | ---: | ---: | ---: |
| `readhttp.Server` | 475.8 / 476.9 / 479.4 | 920 | 5 |
| Fiber | 567.9 / 571.6 / 576.3 | 48 | 3 |
| `readhttp.PublicMux` | 233.9 / 235.1 / 236.2 | 10 | 1 |

### TCP

[First series](public-m2.json) · [Scaling series](public-m2-scale.json) ·
[Repeated scaling series](public-m2-repeat.json) · [Replay repeat](public-m2-replay.txt)

All three local series used the same working tree based on `7a1f165` with
uncommitted changes. Each comparison ran seven rounds, rotating the
server and route order. The generator and server ran in separate
processes on the same machine, with two Go processors each. The generator
checked the status, media type and JSON bytes. A second ID was verified
before warmup. Each warm sample included 500 untimed requests followed
by 10,000 timed requests on HTTP/1.1 loopback. Each lookup returned one
record, each list serialized 20 records. No TLS, database, authentication
or application middleware was involved.

Rates below show minimum / median / maximum across all 21 samples at one
and eight clients and 14 samples at 32 and 128. Tail latency is the median
of the sample p99s. Percentage differences use the unrounded medians.

| Route | Clients | PublicMux RPS | Fiber RPS | PublicMux vs Fiber | PublicMux p99 µs | Fiber p99 µs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | 1 | 30,952 / 31,308 / 32,091 | 29,102 / 30,100 / 30,717 | +4.01% | 61.4 | 63.8 |
| `/items/42` | 8 | 124,175 / 135,451 / 140,110 | 92,661 / 134,441 / 138,971 | +0.75% | 228.1 | 226.5 |
| `/items/42` | 32 | 138,492 / 144,599 / 151,204 | 136,849 / 148,212 / 154,622 | -2.44% | 743.3 | 728.3 |
| `/items/42` | 128 | 80,011 / 132,360 / 137,257 | 101,724 / 133,484 / 141,022 | -0.84% | 2148.6 | 2111.5 |
| `/items` | 1 | 28,105 / 30,960 / 34,238 | 25,988 / 28,273 / 28,608 | +9.50% | 63.2 | 65.2 |
| `/items` | 8 | 98,847 / 135,695 / 147,196 | 118,201 / 128,426 / 132,569 | +5.66% | 229.3 | 229.6 |
| `/items` | 32 | 142,081 / 146,105 / 154,251 | 140,261 / 147,333 / 153,769 | -0.83% | 723.5 | 755.1 |
| `/items` | 128 | 126,373 / 132,217 / 138,642 | 114,188 / 134,154 / 137,098 | -1.44% | 2111.0 | 2133.8 |

Cold first response in microseconds, including the first HTTP connection. Each row uses 21 process starts for each route.

| Server | Lookup | List |
| --- | ---: | ---: |
| Shanraq | 253 / 295 / 2,872 | 238 / 291 / 472 |
| `readhttp.Server` | 259 / 372 / 467 | 271 / 368 / 637 |
| `readhttp.PublicMux` | 262 / 300 / 408 | 269 / 300 / 535 |
| Fiber-v3.7.0 | 282 / 320 / 1,917 | 294 / 322 / 404 |

At eight clients the measured server allocation and throughput medians were as follows.

| Server | Lookup RPS | List RPS | Lookup B/req | List B/req | Lookup objects/req | List objects/req |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Shanraq | 115813 | 114187 | 2273.77 | 2257.9 | 20.01 | 19.01 |
| `readhttp.Server` | 132939 | 131426 | 920.65 | 896.63 | 5.03 | 4.03 |
| `readhttp.PublicMux` | 135451 | 135695 | 10.52 | 8.55 | 1.03 | 0.03 |
| Fiber-v3.7.0 | 134441 | 128426 | 48.69 | 288.66 | 3.0 | 3.0 |

## Interpretation

The recurring benefit is lower server allocation. For a two-character ID
at eight clients the new path used about 99% fewer allocated bytes than
the ordinary loopback route and 78% fewer than Fiber. The improvement depends
on parameter size and repeated public headers. Do not extrapolate these
figures to authenticated requests or longer IDs. Fiber's default
[context lifetime](https://docs.gofiber.io/#zero-allocation) also differs
from the owned strings returned by PublicMux.

The first request always takes the full parser path. Small differences in
cold times cannot establish an advantage from the new matcher. In warm
runs PublicMux led by 0.75–9.50% at one and eight clients. Fiber led
by 0.83–2.44% at 32 and 128. Several ranges overlap substantially and
p99 does not always favor the throughput leader. These are local
observations on two short endpoints. The memory replay isolates a
different cost than the TCP workload. A separate generator and server
on the intended Linux hardware are needed to evaluate saturation and
sustained tail latency.
