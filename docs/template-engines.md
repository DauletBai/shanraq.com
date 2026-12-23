# Choosing an HTML renderer

JetHTTP serves both kinds of pages. Choose a renderer for the **output context**
and the API the application needs. Treat template source as trusted code.

## Text in a fixed structure

Use [Jet Templates](jethttp.md#jet-templates) for text inside supported tags.
Compile once. Use `shnrq html` for generated components with live updates.
Do not interpolate URLs, attributes, scripts, styles or raw markup as text.

- `cmd/perf/workload.go` serves `GET /menu` with `jettmpl`. The new
  `JetHTTP/jettmpl` label separates these measurements from earlier runs.
  Start a new `cmd/perf` report. Files with the old `JetHTTP/template`
  case cannot be resumed or used as a baseline for the new renderer.
- `cache/jet_test.go` uses a two-byte HTML response to test JSON cache isolation.
- `jettmpl/tmpl.go` uses a fixed text escape table. The standard renderer
  remains a test oracle and an indirect dependency through the response API.

## Native links and layouts

Use `jettmpl.CompileHTML[T]` for a single trusted document. For pages sharing
a layout, call `view.ParseNative[T]` once at startup with the root of the
templates filesystem. The following three files form one example.

`layouts/base.html`

```html
<!doctype html><html lang="en"><head><title>{{.Name}}</title></head>
<body>{{template "partials/header" .}}<main>{{template "content" .}}</main></body></html>
```

`partials/header.html`

```html
<header><a href="/">Library</a></header>
```

`pages/book.html`

```html
<h1>{{.Name}}</h1><a href="{{.URL}}" title="{{.Name}}">Read</a>
```

```go
type Book struct{ Name, URL string }

func bookAction(files fs.FS) (shnrq.Action, error) {
    page, err := view.ParseNative[Book](files, "base", "book")
    if err != nil {
        return nil, err
    }
    return view.NativeHandler(page, func(context.Context, shnrq.Input) (Book, error) {
        return Book{Name: "Tea & coffee", URL: "/books/42"}, nil
    }), nil
}
```

Register the action on a GET route. The equivalent in-memory layout API is
`jettmpl.CompileLayout[T](layout, content, files)`. Only the outer layout
may insert `content`, exactly once. Each file must balance independently.
Only reachable `partials/*.html` files are read, including nested paths.
Recursive calls and partial nesting above 16 levels fail at startup.

- For text values use direct exported `string` fields or `map[string]string`. Missing struct
  fields fail compilation. Missing map keys fail rendering.
- Use the text tags supported by `Compile` or `html`, `head`, `title`, `body`,
  `nav`, `a`, `b`, `i` and `br`. Use lowercase tags, double quotes and spaces
  between attributes. A title accepts text and fields only.
- A field can fill the whole value of `title`, `aria-label`, `lang`,
  `class` or an anchor's `href`. Build the URL in Go, including query
  parameters. Supply ordinary strings. The renderer normalizes the URL
  and escapes the HTML attribute. Disallowed dynamic links become
  `#ZgotmplZ`. Supported forms are HTTP(S), mailto and relative references.
  Network-path references, backslashes and ASCII controls are rejected.
  Check allowed destinations separately if links must stay on your domain.
  For literal links with an ampersand use a field instead.
- Only fixed, restricted inline style literals are accepted for email.
  JetHTTP's script-free response policy blocks inline styles. Comments,
  event handlers, scripts, SVG, mixed attribute values, template functions
  and live bindings are outside this grammar.
- Source including all calls and repeated fragments is limited to 64 KiB
  and 64 field occurrences. Output is independently limited to 64 KiB
  after escaping. Invalid UTF-8 fails. `Render` returns owned bytes,
  `RenderInto` borrows a caller buffer and `Reply` returns an owned JetHTTP
  response. Neither render method returns partial output on error.

### Response ownership

For a compiled HTML page, return `page.ReplyFor(in, data)` directly from a
GET or HEAD action. `view.NativeHandler` does this for you. Validation and
size calculation run before the renderer borrows memory. Empty or invalid
pages skip the claim. If the loader already called `in.HTMLBuffer()` or the
input is detached, the renderer allocates an independent body as needed.

The escaped size determines where the renderer writes.

- Up to 4 KiB, JetHTTP lends the connection's small buffer.
- Above 4 KiB, it borrows the smallest fitting buffer from one of four
  shared sizes (8, 16, 32 or 64 KiB). A miss allocates without waiting.
  Once the HTTP frame has its own copy, JetHTTP clears the entire buffer
  and returns it before writing to the socket. Each size keeps at most
  eight idle buffers, totaling at most 960 KiB of idle payload per process.
  Active renders and outgoing HTTP frames use additional memory.
- Above 64 KiB, rendering fails before borrowing any storage.

Both paths share one claim per request, even across copies of the input.
Do not retain the returned bytes in middleware or a background task.

Use `page.ReplyInto(dst, data)` to provide exclusive storage of your own.
Rendering starts at offset zero. Keep the original slice for its capacity.
Only reuse it after the consumer finishes. A short buffer is left untouched.
Use `Reply` for cached responses and work that outlives the request.

## Conditions, lists and components

`CompileHTML` and `CompileLayout` accept conditions and loops. Use a struct
with direct exported fields. The compiler checks every branch at startup.
For example, use the base layout above with `view.ParseNative[Catalog]`
and replace the page body with the following template.

```go
type Item struct {
    Name, URL string
    Available bool
}
type Catalog struct {
    Name string
    Featured Item
    Items []Item
}
```

`pages/book.html`

```html
{{template "partials/book" .Featured}}
<section>
  {{range .Items}}
    {{template "partials/book" .}}
  {{else}}
    <p>No more books in {{.Name}}</p>
  {{end}}
</section>
```

`partials/book.html`

```html
<article>
  {{if .Available}}<a href="{{.URL}}">{{.Name}}</a>{{else}}<span>{{.Name}}</span>{{end}}
</article>
```

- `if` takes a `bool`. `range` takes a slice of structs. In the loop, `.`
  is the current row. The optional empty branch sees the enclosing value.
- Only layouts can load partials. Pass the current value or a direct struct
  field. The outer layout must call `content` unconditionally and exactly once.
- Keep each branch balanced. Use controls between tags, never in an
  attribute or title. A map supports only string slots.
- Each condition, list, component field argument and value slot counts
  toward the 64 field limit. At most 16 nested control blocks including
  scoped components and 512 total visited rows are allowed per render.
  Nested or repeated lists share the row budget, even for invisible rows.
- Keep the input and slices immutable during rendering. The first pass
  validates the selected output before writing to the destination.
  Invalid data in an unselected branch is skipped.

For structured HTML with control blocks, the first pass reads fields using
reflection and records the selected values, loop lengths and conditions.
When those records fit, the writer replays them without further field
lookups. Consecutive uses of the same text field in a block can reuse its
escaped bytes. Links always go through the URL policy separately.

The first top-level list determines how the renderer stores this record.
Small lists and templates without a direct list use 64 local slots. Above
32 rows, a render can borrow one of eight process-wide workspaces with
1024 values and 1024 decisions each (about 146 KiB in total on 64-bit
systems). Each borrower has exclusive access and releases all references
to input and output on return, including on error. The response body
never borrows this workspace.

If the first list has more than 32 rows and its mandatory values alone
exceed 1024 slots, the renderer skips the record entirely. For example,
three independent values per row require 1026 slots at 342 rows.
The compiler counts only unconditional, non-repeated values in the direct
row body. Both validation and output still traverse the selected data.

Otherwise, if all eight are busy, rendering continues immediately with local storage
for 256 slots through 128 rows, or 1024 slots for larger lists. If any
record runs out of space, validation continues and the writer walks the
data again. The same row and output limits apply in every case.

The [tea menu](../examples/catalog/menu/menu.go) formats prices in Go and
uses `CompileHTML` for its [list](../examples/catalog/menu/menu.html).
The fixed site assets and catalog are assembled once at registration.
Both the menu and the static API explorer use `web.DirectHTML`. It takes
a snapshot of trusted, complete HTML and serves it with an ETag. It does
no escaping. Live middleware should read `BytesWritten` for accounting
and leave the response body untouched.

## Notifications

`mail.ParseNative[T](files, "en")` uses the same native HTML grammar for
every locale. A single unsupported HTML translation fails startup. The
subject and plain text still use `text/template`. Existing `mail.Parse`
callers retain the full Go HTML grammar. Native parsing never silently
switches engines.

Each render shares one temporary buffer across subject, text and HTML.
The returned strings belong to the message and survive later renders.
The pool clears returned buffers and drops buffers larger than 4 KiB.

## Existing Go template APIs

| Source | Why it uses Go's `html/template` |
| --- | --- |
| `mail/template.go` | `mail.Parse` preserves arbitrary Go template actions and data types for existing translations. |
| `view/view.go` | Named layouts, page-specific clones, partials and template functions. |
| `shanraq.go`, `jethttp/html.go`, `internal/jethttp/tcp/html.go` | Typed `HTML` and `WebPage` entry points. Keep the HTML template type and discard partial output on failure. |
| `jethttp/web/assets.go` | `Render` executes a named template. `Page` and `DirectPage` pre-render at registration. |
| `cmd/site/main.go` | Embedded layouts and template functions. |
| `cmd/site/audience.go`, `cmd/site/checkout.go`, `cmd/site/waitlist.go` | The privacy, checkout and waitlist handlers use the shared site layout. |
| `cmd/site/highlight.go` | Syntax highlighting escapes source text before adding trusted markup. |

## Verification

- `jettmpl/tmpl_test.go` and `examples/reactive/{main,shop}_test.go` compare
  output with a separate implementation. `scripts/perf/templates/compare_test.go.txt`
  keeps the standard renderer in the comparison module.
- `cmd/site/highlight_test.go`, `jethttp/integration_test.go` and
  `jethttp/web/{direct_test,render_test,response_bench_test}.go` exercise
  the typed APIs, including pre-rendered responses.
- `mail/message_test.go` checks text, attributes, URL filtering and missing data.
- `internal/jethttp/tcp/html_buffer_test.go` and `view/buffer_test.go` check
  buffer ownership, clearing, size boundaries and pipelined GET and HEAD.

To review direct imports including internal and external tests, run

```sh
go list -tags=shanraq_perf -f '{{.ImportPath}} {{.Imports}} {{.TestImports}} {{.XTestImports}}' ./... | grep -F html/template
```

Before migrating a call site, check error behavior, escaping and output size.
For performance comparisons, keep pre-rendered pages separate from pages
rendered on each request.
