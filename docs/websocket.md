# JetHTTP WebSocket

The experimental `shanraq.com/jethttp/ws` package serves UTF-8 text messages
over HTTP/1.1 WebSocket connections. A dedicated listener owns the sockets.
Normal JetHTTP API and browser routes still reject upgrades. The adapter is
optional and uses only Go's standard library.

The listener accepts WebSocket version 13. If the HTTP upgrade reaches the
handshake with a missing or unsupported version, it returns HTTP 400 with
`Sec-WebSocket-Version: 13` and closes the connection. See
[RFC 6455 §4.4](https://www.rfc-editor.org/rfc/rfc6455.html#section-4.4).

## Try the local feed

Run `go run ./examples/websocket` from this checkout. The
[server](../examples/websocket/main.go) sends a complete synthetic deployment
snapshot every second. It listens only on 127.0.0.1:8091. On the same host,
point a local TLS proxy at that port. A minimal Caddy configuration follows.

```caddyfile
https://localhost:8443 {
    tls internal
    reverse_proxy /ws 127.0.0.1:8091
}
```

Use a client that trusts the local test CA. For a browser, serve your test
page and [client.mjs](../examples/websocket/client.mjs) on the same HTTPS
origin. The sample proxy rule only routes the socket. From the page, run

```js
import { watchDeployments } from "./client.mjs";

const stop = watchDeployments(snapshot => console.log(snapshot));
window.addEventListener("pagehide", stop, { once: true });
```

The client retries transient disconnects with randomized exponential delays
up to 30 seconds. It stops after eight retries without a snapshot, after an
explicit stop or after a terminal close such as 1008. The next snapshot
restores the current state. Historical events are not replayed.

## Use a private channel

```go
srv, err := ws.New(ws.Config{
    Host: "studio.example.com", Path: "/ws",
    Origin: "https://studio.example.com",
    MaxConnections: 1024, QueueDepth: 8,
    Authorize: authorizeProject,
})
if err != nil {
    return err
}
```

Implement `authorizeProject(r *ws.Request) string` using a trusted session
store and a fresh permission check. Return an opaque tenant and project
channel such as `tenant/17/project/42`, or the empty string on denial.
The public demo deliberately skips authentication. Never reuse its fixed
channel for private data. Do not let clients select arbitrary topics.

* Start `srv.Serve(ln)` on a private listener. Only the trusted proxy should
  reach it. Preserve Host, Origin, Cookie, Upgrade and Connection. Allow
  HTTP/1.1 GET on the configured literal path, with a single Host, no body,
  no Content-Length and no query parameters. Reject duplicate headers.
  Set the proxy idle timeout above the heartbeat interval.
* Use `n, err := srv.Publish(channel, payload)` to enqueue a local broadcast.
  The payload is copied once for the group. The count measures admissions.
  A disconnected or revoked client may never receive an admitted event.
  A full queue disconnects that subscriber with a best-effort 1013 and
  increments `srv.SlowConsumers()`. Concurrent publishers have no global
  ordering guarantee. Replies can precede queued broadcasts.
* Authorize runs at upgrade, on inbound messages, before outbound text
  and on heartbeats. A changed or revoked grant closes with 1008. Frames
  already in flight cannot be recalled. Treat the request as immutable.
  Callbacks must be concurrency-safe, fast and bounded. Origin checking
  alone does not authenticate a client. Keep secrets out of URLs and logs.
* Without a message handler the feed only accepts control frames. For
  bidirectional service, choose one of the handlers below.
  Validate the application schema and authorize every action. A nil reply
  skips the response. Treat reply bytes as immutable after return. Honor
  the five-second cooperative deadline. Errors and invalid replies close
  with 1011. Apply tenant quotas and handshake rate limits at the edge.
* Use `srv.Shutdown(ctx)` to stop admission and send a best-effort going-away
  frame (1001). The server closes the transport without waiting for a
  peer acknowledgement. A deadline forces socket closure. Close is immediate.

## Choosing a message handler

Use `Config.Handle` for general application work. It receives an owned
message and a separate context with a five-second deadline. Pass that
context to downstream calls. The server cancels it when the callback
returns.

For short synchronous work, set `Config.HandleInline` instead. This
example echoes a small text frame on an already authorized connection.

```go
cfg.HandleInline = func(_ *ws.Request, data []byte) ([]byte, error) {
    return data, nil
}
```

The input is borrowed until the callback returns. Never keep it, pass it
to another goroutine or store it in a queue. Use `bytes.Clone(data)` if
you need a copy. The reply may refer to the input because the server
finishes writing it before reading the next frame. Setting both handlers
causes `ws.New` to return an error.

Inline callbacks share the connection context. A per-connection timer
cancels `req.Context()` on timeout. A timed-out message ends the session.
Cancellation is cooperative and cannot interrupt a stuck callback.
Avoid blocking work here.

The inline echo can reuse the connection buffers for complete text frames
up to 1 KiB. Larger messages, fragments, control frames, broadcasts,
connection setup and application code can allocate. The same size,
UTF-8, frame rate and permission checks apply to both handlers.

Run `go test -run '^$' -bench Peer -benchmem ./jethttp/ws` to compare
the two paths with 128-byte text messages in memory. This measures
framing and dispatch without socket I/O.

## Tuning small request/reply workloads

Start with the default scheduling policy. To test cooperative scheduling
on a dedicated listener, set `cfg.YieldUpTo = 10` before calling `ws.New`.
With two through ten connected sessions the reader calls
`runtime.Gosched()` after flushing a text reply, provided no bytes from
the next frame are buffered. This gives other runnable goroutines a turn.
It never waits for a batch or changes the process CPU settings.

The count includes idle sessions across all channels on this listener.
One session, a count above the configured limit, push traffic and control
frames keep the regular scheduling path. Choose a limit of at least two
within the listener capacity or use zero to disable it. Measure both CPU
time per message and tail latency with your own CPU quota, message sizes
and concurrency. Yielding too often can increase either cost.

### Adaptive scheduling (experimental)

When many subscribers are idle, a connection limit can miss a small group
of busy clients. Set `cfg.AdaptiveScheduling = true` before `ws.New` to
test this case. Leave `YieldUpTo` at zero. The constructor rejects a
combination of both options.

The listener counts each reader at most once per 16 ms window, after a
synchronous text reply with no next-frame data buffered. A sustained
stream can yield from the second eligible reply in the next window.
The experimental ranges depend on the Go runtime's `GOMAXPROCS` value.

| GOMAXPROCS | Active readers in the previous window |
|---:|---:|
| 1 | 6–8 |
| 2 | 6–10 |
| 3 or more | No yielding |

Crossing the upper bound immediately stops yielding for the rest of the
window and the following three windows. Replies are still sent
immediately. The next window collects a fresh sample
before yielding can resume. Falling below the lower bound takes effect
at the next boundary. An empty window or a change in the sampled CPU
setting resets the decision. The scheduler reuses the monotonic timestamp
taken to set the write deadline and requires no timer goroutine. Frame
limits, deadlines and queue capacity stay unchanged.

These ranges are heuristics for small, sustained exchanges. Check both
p99.9 and CPU per message under burst load before opting in. Leave both
options off for an unmeasured workload.

### Broadcast delivery

`Publish` copies the payload once for the channel. For events below
4 KiB, subscribers share a complete immutable, unmasked text frame.
For larger events, they share the payload and use the large reply path.
You can reuse the input slice as soon as the call returns.

The connection writer sends a single small event directly. When more events
are already queued, it checks authorization for each additional event
and stops collecting after eight frames or once the group reaches the
writer buffer size. A large event ends the group and is sent separately.
The writer never waits for another event to fill a group.
Revocation discards the unsent group. Each event remains a separate
WebSocket message in queue order.

Direct TCP connections use a scatter/gather write for a group. Other
connections use the buffered writer. Each group shares a write deadline
and finishes before another writer can send a reply on that socket.

### Large replies

On direct TCP connections, replies with payloads of
4 KiB or more use `net.Buffers` to submit
header and payload together. Other connection types retain buffered
writes. The server serializes each frame and applies a write deadline
in both cases.

## Limits and scope

| Setting | Default |
| --- | ---: |
| Connections per listener | 512 |
| Text message including fragments | 64 KiB (maximum 1 MiB) |
| Frames per connection per second | 64 including control and continuation frames |
| Queued frames per connection | 8 (maximum 64) |
| Ping interval | 20 seconds |
| Read deadline renewed by Pong | 40 seconds |
| Write timeout | 5 seconds |
| YieldUpTo | 0 (disabled) |
| AdaptiveScheduling | false |

For a conservative queue budget, multiply the maximum message size by
queue depth and active connections. Small messages also carry a 2- or
4-byte header. Shared events reduce actual payload storage. Allow for
queue slots, transport buffers and up to eight in-flight broadcast
frames per writer as well.

This is an in-process, best-effort feed. It has no durable history,
cross-replica delivery, binary messaging, compression or negotiated
subprotocols. For durable updates, store events separately and implement
authenticated replay by sequence. Run protocol conformance and long-lived
proxy tests before production use.

Run `go test -race ./jethttp/ws ./jethttp/web ./internal/jethttp/tcp`.
See [RFC 6455](https://www.rfc-editor.org/rfc/rfc6455.html) and the
[OWASP WebSocket security guide](https://cheatsheetseries.owasp.org/cheatsheets/WebSocket_Security_Cheat_Sheet.html).
