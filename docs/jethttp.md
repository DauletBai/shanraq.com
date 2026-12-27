# JetHTTP · Native HTTP/1.1 for web pages and JSON APIs

The root package `shanraq.com` uses `shanraq.com/jethttp` to serve a private backend with
its own HTTP parser, router and TCP server. It uses the Go standard
library. The API may change. Run it on
loopback or an isolated test network until the proxy configuration,
authorization and failure handling have been reviewed for your application.

[Public API](../jethttp/jethttp.go) · [TCP tests](../jethttp/jethttp_test.go) ·
[WebSocket feeds](websocket.md) · [Parser](../internal/jethttp/) · [Current CRUD baseline](benchmarks/jethttp-20261222/README.md)

## Run the book API

Use Go 1.27.5 or later with the [RC9 module](https://pkg.go.dev/shanraq.com@v0.1.0-rc.9/jethttp).
From the repository root, run `go run ./examples/jethttp` to start the
[book API](../examples/jethttp/main.go). To follow along outside the
repository, save the code below in a separate Go module and run
`go get shanraq.com@v0.1.0-rc.9`,
`go mod tidy` and `go run .`. The example intentionally serves public
book metadata to local callers without authentication.

```go
package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	shnrq "shanraq.com"
)

func getBook(ctx context.Context, in shnrq.Input) shnrq.Reply {
	if string(in.Param) != "42" {
		return shnrq.Problem(404, "not_found", nil)
	}
	return shnrq.JSON(200, &struct {
		Title string `json:"title"`
	}{"A short history of Go"})
}

func main() {
	books := shnrq.Resource{Get: getBook}
	cfg := shnrq.Config{
		Host:           "example.test",
		AllowAnonymous: true,
		MaxInFlight:    64,
	}
	srv, err := shnrq.New(cfg, books.Routes("/books"))
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18082")
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Run(ctx, ln, 10*time.Second); err != nil {
		log.Fatal(err)
	}
}
```

Try `curl --http1.1 -i -H 'Host: example.test' http://127.0.0.1:18082/books/42`.
Use Ctrl+C to drain. Calling `Close` forces cancellation. Wait for
`Shutdown` in the main goroutine even if `Serve` has already returned.
An accepted request can finish its reply. Idle sockets, incomplete bodies
and buffered follow-up requests are discarded. On deadline expiry the
server closes remaining connections and returns the context error. A
handler that ignores cancellation can continue running. Disconnects are
detected on I/O. Retrying a timed-out mutation requires application-level
idempotency because a timeout cannot roll back a write.

## Generate a native API

From a framework checkout, use the [API starter](cli.md#jethttp-api-starter)
for a working example with editable models, validation and SQL migrations.
The generated server only listens on IPv4 loopback in development. It
uses anonymous access and process-local data. Anyone who can reach the
listener can change that data. Keep the development proxy private.

`jethttp.CRUD(db, decode)` returns a `Resource` backed by
[`store.Store`](../resource/store/store.go). A decoder returns the writable
input and an empty reply on success, or an error reply to stop a write.
A list accepts one optional `after` ID (default 0) and one `limit`
(1–100, default 50). Keep rows and pages within the response size limit.
POST and PUT require all non-nullable fields, including false and zero values.
Omitted nullable fields become SQL NULL on full replacement.
Implement PATCH separately with an atomic store operation.

For persistent data, provide a configured `*sql.DB` to `endpoints(ctx, db, false)` for local testing
in the generated application. Register the driver there, apply migrations
and check connectivity before listening. The readiness probe checks the
pool while the liveness probe stays independent. Close the pool after server
shutdown.

## Access control and request data

Select exactly one policy. `AllowAnonymous: true` rejects requests carrying
Authorization. Protected listeners use one verifier. Both receive the
request context and the token without the Bearer scheme.

Both policies reject empty and whitespace-only subjects with 401 before
application middleware runs. A 503 response closes the connection.

- `Authenticate` returns a nonblank subject and true on success.
- `ResolveBearer` returns `jethttp.Claims` and an error. Return empty claims
  for invalid credentials (401) or an error for a failed lookup (503).
  Keep the returned slices immutable. Actions can use
  `jethttp.CurrentClaims(ctx)` for a copy or check a grant with
  `jethttp.Permitted(ctx, in.Subject, "books.read")`.
  See [account-backed sessions](auth.md#account-backed-api-sessions).

Never log credentials or send them over an unprotected network. Provide
TLS on the client connection and protect the hop to the backend. See
[RFC 6750](https://www.rfc-editor.org/rfc/rfc6750.html#section-5.3).

For authenticated routes, [subject quotas](ratelimit.md#jethttp) and
[PostgreSQL admission control](postgres.md) wrap native actions. Run
permission checks first, then charge quota, then acquire a database slot.
Set `Reply.RetryAfterSeconds` to a positive whole number to include a
`Retry-After` delay on 429 or 503. Other statuses ignore the field.

Authentication runs before route lookup and application middleware on
requests with a valid host. Missing or rejected tokens yield 401 with a
Bearer challenge. Use `in.Subject` and the resource identifier to check
permissions for each action. For example, register a policy with
`jethttp.New(cfg, routes, requireAccess)` where the middleware is built
from a concurrency-safe permission check.

```go
func authorize(can func(subject, method, path string) bool) jethttp.Middleware {
    return func(next jethttp.Action) jethttp.Action {
        return func(ctx context.Context, in jethttp.Input) jethttp.Reply {
            if in.Subject == "" || !can(in.Subject, in.Method, string(in.Path)) {
                return jethttp.Problem(403, "forbidden", nil)
            }
            return next(ctx, in)
        }
    }
}
```

Set `requireAccess := authorize(can)` before registration. Include HEAD in
read permissions. The server generates request IDs. Only selected headers
reach the action as `UserAgent`, `Accept` and `AcceptLanguage`. The token
is excluded. Treat header values as untrusted input.

Use `in.Query.Get("page")` or `in.Query["tag"]` for repeated values. Check
the number of values for single-valued parameters. Up to 32 pairs are
decoded with Go's URL form conventions. Bad escapes, empty keys, ASCII
controls, invalid UTF-8 and the key `access_token` are rejected. Never put
credentials in a URL.

## Routes, input and replies

|Resource field|Method|Example path|
|---|---|---|
|List|GET, HEAD|/books|
|Create|POST|/books|
|Get|GET, HEAD|/books/42|
|Replace|PUT|/books/42|
|Patch|PATCH|/books/42|
|Delete|DELETE|/books/42|

Only populated actions are registered. Individual `jethttp.Endpoint` entries
accept a literal path or a final named parameter. Literal routes win over
parameters. Duplicate registrations fail at startup. Middleware functions
wrap actions once at registration, outermost first. They can return early
or pass a derived context to the next action.

* Use `in.Decode(&book)` with a typed struct. Go JSON v2 rejects unknown
  struct fields, duplicate names and trailing values. Check required
  fields, lengths and business constraints separately. PATCH should
  distinguish omitted values from zero values.
* Body and ID are owned. Path and Param borrow the receive buffer.
  See [Keeping request data](#keeping-request-data) before retaining them. Use `jethttp.RequestID(ctx)` to correlate downstream
  work. The first request gets one ID. Requests 2–9 split 130 random
  bytes into eight disjoint 26-character base32 IDs. Starting at request
  10, each read of 260 bytes from `crypto/rand` supplies sixteen IDs.
  A single ID can retain a 416-byte immutable string. Short connections
  ending just after a refill can waste more bytes than with eight IDs.
  Use `strings.Clone(in.ID)` if retaining individual IDs for a long time.
  Use IDs for correlation only.
* Return `jethttp.JSON(status, value)` for 200, 201, 400, 401, 403, 404, 409,
  422, 429 or 503. Use `jethttp.Reply{Status: 204}` for an empty reply.
  If you decoded a plain request-local struct and it is safe to return
  every field, `jethttp.JSON(200, &book)` can avoid copies of the record.
  JSON still owns the encoded bytes. Select public fields explicitly if
  the input contains private data. Check custom marshalers before changing
  how an object is passed.
  Internal errors, invalid replies and panics yield a generic 500.
  Unavailable work yields 503.
  HEAD runs the read action without sending the body. Keep reads idempotent.

### Generated CRUD responses

New `shnrq json` output supplies `ShanraqStaticJSONEncoder`. CRUD calls it
on a zero model at registration and reuses the returned function for single
rows on GET, POST and PUT. The function must be safe for concurrent calls
and return independent output for each response. Lists use the regular JSON
encoder. Existing `ShanraqJSONEncoder` implementations still receive the
actual row on each call. Regeneration is optional.

## Keeping request data

RC6 adds three methods to both `shanraq.Input` and
`jethttp.Input`. The public packages share one implementation in
`internal/jethttp/tcp`. Applications import the public packages only.

| What you need | During the action | Safe to keep afterwards |
| --- | --- | --- |
| Route parameter | Read `in.Param` | `in.ParamString()` |
| Path without query | Read `in.Path` | `in.PathString()` |
| Independent request including body and query | Call `in.Clone()` | The returned copy |

For example, capture just the book identifier before starting a goroutine.

```go
id := in.ParamString()
go recordView(id)
```

On RC5 use `string(in.Param)` or `string(in.Path)`. An assignment such as
`saved := in` still shares the receive buffer. Never write to either borrowed
slice. Their capacity is limited to their length in the new implementation.
Reading bytes within the action requires no snapshot.

Clone copies the body, both path slices and every query value slice. It shares
immutable strings and drops the HTML scratch buffer. Avoid retaining sensitive
data unnecessarily. The request context still expires on return, timeout or
shutdown. Use a separately managed worker context for background tasks.

## Bounded HTML

A read action can return `jethttp.HTML(page, data)` using a trusted
`shanraq.com/jettmpl/layout` parsed at startup. The server sends escaped HTML with
status 200 for GET and the same headers without a body for HEAD.
The content policy blocks scripts, styles, external resources, embedding
and form submissions. Template errors, invalid UTF-8, pages over 64 KiB
and HTML returned by write actions result in a generic JSON error.
Use this for small, read-only documents behind the same proxy contract.
### Web starter

`shnrq new ../web example.org/web` selects JetHTTP. In `web.go`,
`view.Parse` compiles embedded templates, `view.Handler` loads typed data
and `PublicPages` registers public slugs as GET routes. Dynamic handlers
remember only a bounded allocation hint for each route. The loader and
`shanraq.com/jettmpl/layout` still run on every request.

Use `set.PreRender("home", data)` to produce an action at startup when every
reader should get the same HTML. Check the returned error before listening.
This is explicit in the generated web starter. Never pre-render private
content, per-request tokens or expiring links. Each response owns its bytes.
Keep templates and functions under application control, pass untrusted text
as ordinary data and let `shanraq.com/jettmpl/layout` escape it for its context.

For the website profile, `web.Page` builds a public page at startup and
`web.Render(w, status, pages, "layout", data)` buffers a dynamic page.
Call it before any output. A rendering error discards the partial page
and produces a generic 500 response with caching disabled.

`view.Static`
preloads CSS, JS, SVG, PNG, JPEG and WebP under `/static/` at startup.
Use a trusted public directory with up to 1,024 files, 64 KiB per file
and 8 MiB total. No request opens a file. Do not store uploads there.

The web starter enables `BrowserReads` for a fixed set of navigation
headers on GET and HEAD. The JSON starter leaves it off. Cookies and
untrusted forwarding headers remain unsupported. Web pages allow scripts,
styles, images and connections from the same origin. Standalone `HTML`
keeps the stricter policy. Use the [website profile](../jethttp/web/) for cookies, forms and file transfers.

For immutable public content in `jethttp/web`, `web.DirectPage` keeps
the pre-rendered bytes private and sends them alongside validated headers.
The live `Response.Body` stays empty. Use `BytesWritten` for accounting.
Middleware can add headers before dispatch returns. Use `web.Page` when
middleware needs to inspect or transform the buffered body. Do not mix a
direct page with other writes or streams. The 4 MiB buffer limit applies.

## Jet Templates

`shanraq.com/jettmpl` is an experimental renderer for bounded HTML.
For script-free layouts, quoted attributes and links, see
[native links and layouts](template-engines.md#native-links-and-layouts).
For live text bindings, use the text-only API below. Use [shnrq html](cli.md#generate-a-typed-page) to generate a Go
struct for each trusted template. This example uses `views/native/book.html`.

```html
<article><h1>{{.Title}}</h1><p>{{.Author}}</p></article>
```

```go
func book(context.Context, shnrq.Input) shnrq.Reply {
    return BookPage{Title: "Go & Rust", Author: "A. Reader"}.Reply()
}
```

The generator checks the template and emits typed field access. For flat
pages like this one the application compiles its embedded string once at
initialization. Each call escapes plain
strings into a new response. For direct use, `jettmpl.Compile` returns an error
on unsupported input. Pass values to `Reply` in `Fields()` order. A repeated
field takes one argument. Invalid UTF-8, incorrect argument counts and output
over 64 KiB fail without exposing a partial page.

Use up to 64 occurrences of `{{.Field}}`. Names start with an uppercase ASCII
letter and contain up to 63 ASCII letters and digits. The generator reserves
`Reply`, `Live`, `ReplyInto` and `LiveInto`. Use balanced lowercase tags such as `main`, `h1`, `p` and
`strong` without attributes. The [allowlist](../internal/jetmarkup/markup.go) excludes
scripts, styles, SVG and links. Use `shanraq.com/jettmpl/layout` for template functions,
named layouts and partials. Keep scripts and CSS static. See [choosing a renderer](template-engines.md)
for the existing call sites and migration checks.

### Reusing response memory

`Reply()` and `Live()` return independent bodies. For short-lived responses
you can lend the renderer a buffer instead.

```go
func book(_ context.Context, in shnrq.Input) shnrq.Reply {
    page := BookPage{Title: "Go & Rust", Author: "A. Reader"}
    return page.ReplyInto(in.HTMLBuffer())
}
```

`LiveInto` accepts the same buffer and adds the browser bindings. On a
JetHTTP GET or HEAD, the first call to `HTMLBuffer` borrows a cleared 4 KiB
buffer allocated lazily per connection. Additional calls return nil.
A nil or undersized buffer still works. Larger responses can allocate
separately and do not increase the retained buffer size.

The renderer starts at offset zero. The returned body may alias the buffer.
Pass the reply straight back to JetHTTP. Never store or share the borrowed
slice or reuse it after building the response. Use the owning methods for
caching and asynchronous work. When supplying your own slice, wait until
the consumer has finished reading the response before reusing it.

For a page compiled with `jettmpl.CompileHTML` or `view.ParseNative`, use
`return page.ReplyFor(in, data)` to borrow only after checking the escaped
size. Up to 4 KiB this uses the connection buffer. Larger pages up to 64 KiB
use shared buffers that are cleared and released after frame encoding.
`view.NativeHandler` uses this path automatically. To supply your own
buffer, use `page.ReplyInto(dst, data)`. See [response ownership](template-engines.md#response-ownership).

### Layouts, components and lists

The CLI also compiles a subset of Go template syntax into direct Go loops
and branches. Use this path for live updates and inline `define` blocks.
For server-rendered lists with links, nested scopes or an empty state,
see [native control flow](template-engines.md#conditions-lists-and-components).
The runtime `jettmpl.Compile` handles flat text fields.

The [shop example](../examples/reactive/views/native/) combines three files.
The entry page defines the content and calls a shared layout.

```html
{{define "content"}}<section>{{range .Products}}{{template "card" .}}{{end}}</section>{{end}}{{template "layout" .}}
```

`layout.html` receives the page and calls its content block.

```html
<main><header><h1>{{.Title}}</h1><p>{{.Subtitle}}</p></header>{{template "content" .}}<footer>Shanraq Tea House</footer></main>
```

`card.html` receives the current row.

```html
<article><p>{{.Region}}</p><h2>{{.Name}}</h2><strong>{{.Price}}</strong>{{if .InStock}}<em>In stock</em>{{else}}<em>Sold out</em>{{end}}</article>
```

Run `shnrq html shop` again whenever any of these files changes.
The generator emits `ShopPage` with a `Products []ShopPageProductsItem`
field. Each item has three strings and an `InStock bool`. Format prices
before rendering. Generated components share a validated span marker per
text field. Run the generator again to pick up this optimization in existing
pages. ASCII fields are checked for escapes during copying. Non-ASCII text
still requires valid UTF-8. Components always take the current value (`.`). Names
resolve to entry definitions first, then sibling files under `views/native`.

Close tags within each branch, component and list body. Each top-level
list field can appear once and takes up to 512 items. Nested lists,
`range` with `else`, variable declarations and pipelines are unsupported.
The compiler limits combined source to 64 KiB, expansion depth to 16 levels
and expanded nodes to 512. The 64 KiB response limit includes live bindings.

### Optional reactive updates

Run `go run ./examples/reactive` and visit [the clock](http://127.0.0.1:18087).
`Live()` returns the initial text wrapped in named spans and uses the web
starter's same-origin policy. Register `view.Static(jettmpl.Client)` and the
application's embedded `jet.js` at startup as in the [example](../examples/reactive/).
Both deferred scripts load from `/static/`. Serve only trusted assets there.
`Reply()` keeps the script-free policy.

```js
const update = JetTemplate.bind(document.querySelector("main"))
update({ Time: new Date().toLocaleTimeString() })
```

Open [the tea catalog](http://127.0.0.1:18087/shop) to try list updates.
The page includes an inert row template populated with zero values. Send
a complete array to replace a list, including fields in conditional branches.

```js
update({ Products: [{ Name: "Mint & Lemon", Region: "Morocco", Price: "$11.00", InStock: true }] })
update({ Products: [] })
```

The client validates the entire update before changing visible nodes.
It clones trusted markup for new rows and changed branches. After the first
update, rows at the same position with unchanged conditions keep their DOM
nodes. Only changed text spans receive `textContent` writes. Matching is
positional, so a sort can change the product displayed by a node.
Top-level booleans are resolved on the server. Use a new response to
switch those branches. Live lists add a `div` container and a `div` per row,
so use a block container such as `section`. Both row branches are visible
in the empty prototype. Never put confidential text in template literals.

The [browser check](../examples/reactive/testdata/shop_test.js) runs on a
detached copy of the catalog after `/shop` loads. It checks text updates,
branch replacement, invalid input and empty lists.

Repeated fields update together. The application supplies data
and decides when to update. The helper does not open a network connection,
evaluate expressions or rebuild the page. Bind again if you replace the root.

## Which context should I use?

`New` starts a normal Go timeout at dispatch. Use this default for
database calls, RPCs, middleware reading arbitrary values and handlers
waiting on `ctx.Done()`. `Polling: true` is an explicit alternative for
short synchronous operations. Both listeners use a fresh context per
request. Neither reuses IDs, timers or contexts between requests.

Starting with request 10, polling contexts on a connection share a
reference to the parent, the immutable ID block and a clock origin.
Each request records its own expiry relative to that origin. Idle time
between requests never consumes the next request's budget. An earlier
parent deadline or an offset that would overflow uses an absolute
deadline instead. Each request keeps its own cancellation state.
Keeping a context after dispatch does not retain other request contexts
or the mutable ID generator.
A retained ID alone does not keep the parent alive.

The deferred implementation fixes the deadline at entry,
bounded by the parent deadline. It checks the parent and the clock on
`Err()`. One atomic pointer records whether anyone needs a standard
context. Synchronous completion marks the scope canceled without allocating
a timer. If observation races completion, a single state wins and competing
observers cancel unused timers. A subscriber can therefore pay for an
extra allocation compared with VIII. The default timeout path is unchanged.
Reading the request ID or the deadline needs no timer. Waiting
on `Done()`, deriving a cancelable child or reading an unrelated value
materializes a standard context with the original deadline. Returning
cancels outstanding work. Late observers still see cancellation.
If both the parent and the deadline have expired before the first
observation, the parent can determine the cause. Use the eager default
if the exact order matters.

## Response buffer lifetime

The encoder reuses storage on the same connection. After a large response
leaves more than 16 KiB of capacity, eight consecutive writes of at most
4 KiB release the backing array. The next ordinary response starts at
512 bytes. If a large buffer is needed again, the threshold rises to
128 small writes for the rest of that connection. A pipeline counts as
one write. This favors retaining capacity for recurring bursts.

Idle time alone does not trigger a trim. The connection can still hold
the large buffer until another write or close. Sparse large responses
beyond the threshold can incur new allocations. These limits concern
encoder capacity only, independent of the maximum allowed JSON size.

## Pipelined reads

Set `Config.BatchReads = true` only for fast, independent GET and HEAD
handlers. When a client has already sent several complete requests on
one HTTP/1.1 connection, the server can send up to eight ordered replies
in one `net.Conn.Write`. It never waits for another request to fill a group.
An ordinary client that waits for each response gains no batching.

Each request still has its own ID, admission check, authentication,
context and action. The next request can join only after a 200 response,
while the accumulated replies fit in 4 KiB and less than half the write
budget has elapsed. The last reply can take the group over 4 KiB.
Incomplete frames, malformed headers and mutations stay in the normal
loop. Connection close, shutdown and the request limit end the group.

The first reply's write deadline applies to the whole group. A slow
later action can delay earlier replies or leave no time to write them.
Keep the default for unpredictable work or clients that need immediate
delivery. A single Go write can still require multiple kernel calls.

## Operational limits

|Setting|Default|Behavior|
|---|---:|---|
|MaxConnections|512|Close excess sockets before dispatch|
|MaxInFlight|MaxConnections|Return 503 and close when every action slot is busy|
|MaxRequests|0|Unlimited, or close after the configured number of replies|
|HeaderTimeout|5 s|First header or remaining bytes of an incomplete header|
|BodyTimeout|5 s|Finish reading an incomplete JSON body|
|IdleTimeout|15 s|Wait for the next request|
|WriteTimeout|5 s|Write one response or one group of responses|
|BatchReads|false|Combine buffered GET and HEAD responses|
|RequestTimeout|4 s|Cooperative timeout including the verifier and action|

Set a smaller in-flight limit to protect downstream pools. The limit covers
authentication through action completion. Incoming bodies and outgoing
writes are bounded separately by connection count, size and deadlines.
On busy sockets idle and write deadlines of one second or more can fire
up to 1% early, capped at 50 ms. Request deadlines remain independent.

## Adaptive overload protection

Use one optional limiter per dependency
and latency budget. Share it across the actions using that resource. Keep
health checks and unrelated work outside it.

```go
// readBook is a jethttp.Action. The example leaves four of 20 pool
// connections for other callers. Each read holds at most one connection.
reads, err := jethttp.NewAdaptiveLimit(2, 16, 10*time.Millisecond)
if err != nil {
    return err
}
routes := jethttp.Resource{Get: reads.Middleware(readBook)}.Routes("/books")
```

Run authorization and subject quotas first. Wrap pool acquisition and work
inside the limiter. Keep the independent server limits and database gate.
Size the maximum for the total number of replicas and connections per
action. Choose a target from healthy action durations, including waiting
for the dependency, with headroom below the request deadline. The target
is a feedback signal, not a timeout.

The initial limit is the maximum. By default, excess work receives 503 with
`Retry-After: 1` before entering the action. The server closes that
connection. Admitted actions keep their slots until they return. All
policies run synchronously and never retry an action.

For brief, clustered arrivals, opt into a bounded FIFO wait instead:

```go
reads, err := jethttp.NewAdaptiveLimitWithWait(2, 16, 10*time.Millisecond, 4, 3*time.Millisecond)
if err != nil {
    return err
}
```

This lets four more requests wait up to 3 ms while all 16 slots are
occupied. The wait budget must be positive and at most the action target.
A full queue, expired wait or reduced limit rejects excess work. A cut
invalidates pending admissions. Cancellation while waiting skips the
action and does not increment the local rejection counter.

Only queued requests need a timer and a place in the queue. They retain
request memory while waiting. Queue time consumes the request deadline
and increases client latency. It is excluded from the action feedback
signal. Use a single queue per dependency and measure end-to-end latency
before enabling it.

For actions with similar service times, experiment with a predictive FIFO.
Choose one constructor per dependency.

```go
reads, err := jethttp.NewPredictiveLimit(2, 16, 10*time.Millisecond, 4, 3*time.Millisecond)
if err != nil {
    return err
}
```

Requests with an available slot still run immediately. At the ceiling,
the limiter first requires eight successful action samples. It smooths
durations using a weight of 1/8 for each subsequent sample. A downstream
503, deadline expiry during an action, limit cut or idle reset clears the
estimate. A cancellation or unrelated error supplies no timing sample.

The limiter reserves the smoothed action duration
plus the smoothed absolute deviation for each excess arrival
within both the target and remaining request deadline. The smaller of the
remaining budget and the configured wait bounds queue time. It estimates
when a slot will be free from queue position, concurrency and time already
spent at capacity. It checks the budget again before starting queued work.
For example, an 8 ms estimate under a 10 ms target leaves at most 2 ms
to wait, even with a configured 3 ms wait. A sudden slowdown can still
cause late responses. Keep an independent deadline and compare successful
responses within the client latency budget before choosing this policy.

The following feedback rules apply to all adaptive policies.

* A slow sample is a 2xx beyond the target, a downstream 503 or a request
  deadline. Other errors and cancellations do not train the limiter.
* After at least eight samples and 100 ms, a slow share of 20% or more
  cuts the limit by a quarter, rounded down with a minimum cut of one.
  For latency alone, a second slow action must have started after the
  first slow completion in that window. A group delayed by a single pause
  can otherwise trigger an unnecessary cut. A downstream 503 or deadline
  counts as confirmation within the window.
* Under saturation, eight consecutive severe samples (at least twice
  the target, 503 or deadline) can halve the limit early. A slow success
  must have started after the first severe completion in the streak to
  trigger this cut. This guards against reacting to one stalled batch.
  The new limit rounds down. Both reductions respect the minimum.
* A saturated window with fewer than 5% slow samples can add one slot
  after eight samples and 50 ms. Unused capacity alone never triggers
  an increase. After an increase, the next saturated window can add
  one more slot sooner if all sampled actions met the target and the
  limiter refused work since the first sample of that window. This
  takes at least eight samples and at least twice the current limit in
  samples. The shorter window lasts the target duration clamped to
  10–50 ms. A cut, an idle reset or a window without an increase
  restores the ordinary pace.
* Late completions from a previous limit release their
  slots without contributing to the next decision. A gap longer than
  the greater of one second and the target clears the sample window.

Use `reads.Stats()` for a snapshot of active work, current limit and
cumulative admission, rejection and adjustment counters. Downstream
errors count as admitted work. `RejectedAtMax` counts local refusals at
the configured maximum. Subtract it from `Rejected` to count refusals
at reduced limits. For an interval, use differences of two snapshots.
`Waiting` is the current number queued. `AdmittedAfterWait` counts
admissions from the queue and is included in `Admitted`.
`RejectedByPrediction` is included in `RejectedAtMax`. It covers
insufficient history, a forecast that exceeds the budget and a shortened
wait that expires. A full FIFO alone never increments this counter.
Equal minimum and maximum disable limit changes. Only the predictive
policy still samples service times in this configuration. See the
[controlled comparisons](production.md#rehearse-failure-and-recovery).

## Proxy contract

For the JSON profile, terminate TLS at the proxy and normalize requests before forwarding.

* Send HTTP/1.1 to one configured Host with an optional explicit port.
  Host comparisons ignore ASCII case and include the port. Paths use
  simple ASCII segments. No escaped paths, dot segments or trailing
  slashes except the root. Headers including the request line fit in
  2,048 bytes. Header names are case insensitive, use a single space
  after the colon, and send each field at most once.
* Allowed fields are Host, User-Agent, Accept, Accept-Language,
  Accept-Encoding, Authorization, Content-Length, Content-Type,
  Cache-Control (no-cache only) and Connection (close or keep-alive). Configure the proxy to omit other
  fields including X-Forwarded-For. Do not rely on client IP information
  or on automatic compression or content negotiation.
* POST, PUT and PATCH require `Content-Type: application/json` and a
  decimal Content-Length of 1–65,536 without leading zeros. Media type
  names are case insensitive. Omit parameters such as `charset`. Repeated
  object members and invalid Unicode are rejected. GET, HEAD and
  DELETE have no body framing. Responses are limited to 65,536 bytes.
  Invalid framing closes the stream. See
  [HTTP/1.1 framing](https://www.rfc-editor.org/rfc/rfc9112.html#section-6.3).
* There is no built-in TLS termination, chunked transfer, upgrade,
  HTTP/2, streaming, retry policy or fallback. For general HTTP
  services see [production guidance](production.md).

## Website profile

The [site](../cmd/site/main.go) registers handlers with `web.Routes`.
Call `Compile` once after registration. A handler receives a `*web.Response`
and a `*web.Request`. A GET route also accepts HEAD. Configure allowed hosts
and a body limit in bytes before starting the listener.

```go
var pages web.Routes
pages.Handle("GET /hello", func(w *web.Response, r *web.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    _, _ = w.Write([]byte("Hello"))
})
server, err := web.New([]string{"example.test"}, 4096, pages.Compile())
```

Check the error before calling `server.Serve(listener)`. On termination,
call `server.Shutdown(ctx)` with a deadline. If shutdown has started when
the browser response commits its headers, the server sends `Connection: close`.
Already committed headers cannot change. The site runs behind a trusted
proxy. See the [wire tests](../jethttp/web/web_test.go) for request framing.

Both listeners process complete HTTP requests returned with a final read.
Incomplete headers and bodies never reach a handler. A closing response
ends the pipeline, even when the next request is already buffered.
Early HTTP rejections include `Date`, `Connection: close` and a zero
content length. A disconnected peer might receive no response.

## Verify locally

Run `make check-jethttp` for parser, TCP, website and allocation checks.
The [connection tests](../jethttp/lifecycle_test.go) exercise 2,048 requests
on one socket and concurrent shutdown with pending work. Run
`make fuzz-jethttp FUZZTIME=30s` to exercise each parser target for 30 seconds
with one worker. CI runs five seconds per target. The targets check split
headers, agreement between the two Host parsing paths, and browser and
WebSocket handshake framing. These checks cover the supported proxy profiles.
See [the historical matrix](benchmarks/README.md) and the
[current commands](../CONTRIBUTING.md#validate-the-checkout).

## API errors

Use `jethttp.Problem(422, "validation_failed", map[string]string{"state": "invalid_choice"})`
to return `{"error":"validation_failed","fields":{"state":"invalid_choice"}}`.
Only supply public error codes. Existing custom actions retain control over their replies.
All action listeners reject duplicate JSON keys before invoking a handler.
A malformed HTTP frame can close the connection with an empty error response.

Generated CRUD returns 400 for decoding errors, 422 for missing fields or
invalid choices, and 404 for missing records. PostgreSQL unique and foreign key
conflicts return 409. Check and not-null violations return 422. Unexpected
storage errors return a generic 500. See [typed resources](cli.md#typed-resources-and-migrations).
