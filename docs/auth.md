# Access control

## JetHTTP bearer tokens

Use `auth "shanraq.com/auth"` with an application-owned database pool.

```go
tokens := auth.Tokens{DB: db}
cfg := shnrq.Config{Host: "api.example.com", Authenticate: auth.Bearer(tokens.Lookup, "read")}
```

Issue credentials after identity verification. Serve behind a trusted TLS
proxy. Each request checks the token digest, expiry, subject and every
required permission. An unavailable lookup also denies access. Actions read
the verified subject from `in.Subject`. These permissions apply to the entire
listener. Enforce additional resource rules inside each action.

## Browser sessions

Register sessions explicitly on a JetHTTP browser listener. Configure the
reverse proxy to terminate HTTPS and preserve the public Host and Origin.
The in-memory example loses its accounts on restart.

```go
sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{
    AllowRegistration: true,
})
if err != nil { return err }
var routes web.Routes
sessions.Register(&routes)
routes.Handle("GET /private", sessions.Require()(func(w *web.Response, r *web.Request) {
    id, _ := auth.Current(r.Context())
    web.JSON(w, 200, id)
}))
server, err := web.New([]string{"books.example.com"}, 32<<10, routes.Compile())
```

Use `shanraq.com/jethttp/web` for the browser API. Writes require a single
`X-Shanraq-Request: 1` header and the matching HTTPS Origin. If present,
`Sec-Fetch-Site` must be `same-origin`. Submit credentials as JSON to
`POST /auth/register` and `POST /auth/login`. The secure, host-only cookie
is sent by the browser. `GET /auth/me` reads the current identity,
`POST /auth/logout` revokes the current session and `POST /auth/logout-all`
revokes all sessions for the user. Use `Require("edit")` or `RequireRole("editor")`
to restrict a handler. Registration is off by default.

For persistent accounts apply the PostgreSQL migrations and use
`auth.NewPostgresStore(db)`. All instances need the same secret 32-byte
`SecurityKey` to enable TOTP and recovery codes. Email verification and
password reset also need a configured `SendMail` callback. Protect these
routes with a shared rate limiter when running multiple instances.
