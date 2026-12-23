# File storage

Register `store.Register(routes, lookup)` before compiling `web.Routes`.
Use a trusted token lookup. Bound the body in `web.New`, allowing for
multipart overhead. Store files outside the public assets directory.

Use `POST /files` for uploads, `GET /files` to list files and
`DELETE /files/{id}` to remove one. Preview a file with
`GET /files/preview/{id}`. If sharing is configured, `POST /files/link/{id}`
creates a temporary URL. Treat the complete URL as a credential.

See [handlers](../storage/http.go) and [access tests](../storage/http_test.go).
