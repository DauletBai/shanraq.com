# Shanraq Go architecture

[JetHTTP](jethttp.md) owns the listener, HTTP/1.1 framing and routing.
The [root package](../shanraq.go) exposes the action API.
[Web handlers](../jethttp/web/) use the same connection lifecycle and
route compiler with a browser-specific request parser. The listener
profile is selected at startup. Requests never switch between profiles.

Use actions for typed replies and CRUD, or web handlers for browser
headers, form bodies, cookies and file transfers. The generated web
starter uses the action profile with bounded HTML and assets. The
[public website](../cmd/site/main.go) uses the web profile.

## Follow a browser request

The [Routing example](https://shanraq.com/go) registers `GET /hello/{name}`
on `web.Routes`. The compiled handler receives the capture in `r.Param`.
The [catalog](../examples/catalog/menu/menu.go) exposes one set of teas
as JSON at `/api/menu` and as pre-rendered HTML at `/examples/catalog`.
[Jet Templates](template-engines.md) compiles that list at startup. Complex
site layouts with scripts and SVG still use Go’s contextual HTML renderer.

## Stream updates

[JetHTTP WebSocket](websocket.md) owns a separate listener for text frames.
Route upgrades there at the TLS proxy. Keep normal pages and API traffic on
their original listeners. A subscriber that reconnects needs fresh state.
