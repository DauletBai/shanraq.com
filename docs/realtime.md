# Real-time channels

Run `go run ./cmd/site` and open [Real-time orders](http://127.0.0.1:8080/examples/realtime)
in two tabs. Select Almaty in both. Choose WebSocket in one tab and
server-sent events (SSE) in the other. Send an update in either tab.
Disconnect one tab, publish another update, then reconnect to see replay.
Choose Astana to switch to a separate stream. The demo runs in development
and keeps orders in memory.

## Connect an application

Import `shanraq.com/realtime`. Pass the application lifetime context to
`New`. Declare channels once at startup. A channel represents one audience.
Every subscriber can see every message on its channel.

```go
hub := realtime.New(ctx, realtime.Options{})
orders := hub.Channel("orders", sessions.StreamAccess("orders.read"))

mux.Handle("GET /events/orders", orders.SSE())
mux.Handle("GET /ws/orders", orders.WebSocket(nil))
mux.Handle("GET /client.js", realtime.Client())
```

Here `sessions` is an [auth.Sessions](../auth/sessions.go) instance. For a
deliberately public feed, pass `realtime.Public` as the second argument to
`Channel`. The hub rejects nil policies and duplicate names at startup.
Names are 1 to 64 ASCII characters, begin with a letter or digit, and may
include dots, underscores and hyphens.

Publish a JSON value after committing the underlying business change.
Handle the returned error separately from the transaction result.

```go
err := orders.Publish(struct {
    ID    int64  `json:"id"`
    Stage string `json:"stage"`
}{ID: 7, Stage: "brewing"})
```

Each publication is encoded once. The hub assigns a channel-specific ID
and delivers events in publication order. Concurrent publishers share the
same ordering. Success means the hub accepted the update. Clients do not
acknowledge delivery.

## Browser client

Serve the embedded ES module from the same origin. Import it from an
external module script under the default content security policy.

```js
import {connect} from '/client.js';

const orders = connect('/events/orders', {
  transport: 'sse',
  onState: state => console.log(state),
  onEvent(event) {
    if (event.type === 'message') console.log(event.data);
    if (event.type === 'reset') location.reload();
  }
});
window.addEventListener('pagehide', () => orders.close());
```

For WebSocket, change the path to `/ws/orders` and the transport to `'ws'`.
Use `orders.send(value)` only on a connected, writable WebSocket. SSE clients
can submit commands through an authorized POST handler. The helper retries
transient disconnects with randomized exponential delays capped at 15 seconds.
It never resends writes. Call `close()` to stop retrying. A server policy
close (1008) also stops WebSocket retries. Browser APIs can hide the reason
for a rejected handshake. Stop the client on logout.

## Replay and recovery

Both transports carry the same JSON envelope.

```json
{"channel":"orders","id":"example.7","type":"message","data":{"id":7,"stage":"brewing"}}
```

- `ready` establishes the cursor. A new connection starts at the current tip.
- `message` carries application data. Use the last processed ID to resume.
- `reset` means the cursor is stale, unknown or outside the retained history.
  Refresh authoritative state through the application API.

The browser helper remembers the cursor for the lifetime of the subscription.
Pass `after` to resume an earlier subscription. A native
[EventSource](https://html.spec.whatwg.org/multipage/server-sent-events.html)
can send `Last-Event-ID`, which takes priority over the `after` query
parameter. Treat IDs as opaque. Registering a connection and reading history
happen under the same lock to avoid gaps between replay and live delivery.

History and subscriptions live in a single Go process. After restart or a
switch to another instance, clients must handle reset. To publish events
across replicas, use [distributed.Forward](distributed.md#broadcast-to-each-server)
with a separate durable consumer group for each server. Deduplicate forwarded
messages by the inner topic and sequence. The browser cursor remains local.

## Private channels and incoming commands

`sessions.StreamAccess` checks the current session cookie and every required
permission at connection time, at each heartbeat and before handling a
WebSocket text message. It checks revocation, account revision, idle and
absolute expiry without refreshing the session. An idle subscriber can
receive updates until the next check. Use separate channels and ownership
checks for different tenants. When access changes must take effect before
the next message, send an invalidation hint and authorize the subsequent
API read.

A nil WebSocket callback makes the stream read-only. A writable channel
should authenticate each command, validate its structure and check the
specific action. In the following example the sender requests a refresh.

```go
canRefresh := sessions.StreamAccess("orders.refresh")
mux.Handle("GET /ws/commands", orders.WebSocket(func(r *http.Request, raw []byte) error {
    if !canRefresh(r) || string(raw) != `"refresh"` {
        return errors.New("command denied")
    }
    return orders.Publish("refresh")
}))
```

A callback error closes that socket with code 1008. The callback runs
synchronously on the handler. Bound database operations with a timeout.
Keep authorization independent of the browser origin check. Clients without
an Origin header still need credentials for private channels.

## Limits and operation

| Option | Default | Scope |
| --- | --- | --- |
| MaxConnections | 1024 | Active handlers across all channels |
| Queue | 32 | Pending events per subscriber |
| History | 64 | Retained events per channel |
| MaxBytes | 16384 | Published JSON payload or incoming text message in bytes |
| FramesPerSecond | 128 | Incoming WebSocket frames per connection in a one-second window |
| Heartbeat | 15 seconds | SSE comment or WebSocket ping and access recheck |
| WriteTimeout | 5 seconds | Each network write |
| Origin | Request origin | Exact public origin when TLS terminates at a trusted proxy |

For a reverse proxy, set `Origin` to the browser-facing origin such as
`https://shop.example`. Forward the original Host and the HTTP/1.1 upgrade,
disable response buffering for SSE and set idle timeouts above the heartbeat
interval. The WebSocket implementation supports [RFC 6455](https://www.rfc-editor.org/rfc/rfc6455.html)
version 13 text, continuation, ping, pong and close frames. Binary messages,
compression, subprotocol negotiation and HTTP/2 WebSocket upgrades are
outside this implementation. SSE uses standard HTTP streaming. Preserve
[ResponseController](https://pkg.go.dev/net/http#ResponseController) support
in middleware and exclude these routes from response caches.

A full queue detaches its subscriber. A full hub returns HTTP 429 and a
closed hub returns 503. Read `hub.Stats()` for active connections, accepted
publications, slow subscribers and rejected admissions. Cancellation of
the application context signals all subscriptions. Call `hub.Shutdown(ctx)`
with a fresh deadline to wait for handlers, including upgraded connections.

Run `make test-realtime REALTIME_CLIENTS=512` for a mixed loopback delivery
test and `make bench-realtime` to measure in-memory broadcast cost. See the
[performance guide](performance.md#real-time-delivery) for interpretation.
