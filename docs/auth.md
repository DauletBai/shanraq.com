# Accounts, browser sessions and access control

Run `go run ./examples/accounts` from the framework checkout. Open
[localhost:8082](http://localhost:8082/) and create a disposable account.
**Read reports** succeeds with HTTP 204. **Open admin area** returns 403.
Reload the page to resume the session. Change your password to sign out on
every device. Restarting the demo clears all users and sessions.

## Protect routes

Create one session service per application and reuse it across requests.
The following function takes an existing mux and two application handlers.

```go
func registerRoutes(mux *http.ServeMux, store auth.SessionStore, reports, admin http.Handler) (*auth.Sessions, error) {
    sessions, err := auth.NewSessions(store, auth.SessionOptions{
        AllowRegistration: true,
        DefaultRoles:      []string{"member"},
        Roles: map[string][]string{
            "member": {"reports:read"},
            "admin":  {"reports:read", "reports:publish"},
        },
        Lifetime:    12 * time.Hour,
        IdleTimeout: 30 * time.Minute,
    })
    if err != nil {
        return nil, err
    }
    sessions.Register(mux)
    mux.Handle("GET /reports", sessions.Require("reports:read")(reports))
    mux.Handle("GET /admin", sessions.RequireRole("admin")(admin))
    return sessions, nil
}
```

Use `auth.NewMemoryStore()` for development or `auth.NewPostgresStore(db)`
for persistence. Registration is off by default. Enable it only if anyone
may create an account and receive the default roles. For invitation-only
apps, leave it off and call `sessions.CreateUser(ctx, username, password)`
from a trusted provisioning flow.

- `sessions.Require()` accepts any signed-in user.
- `sessions.Require("reports:read", "reports:publish")` requires both permissions.
- `sessions.RequireRole("admin")` checks role membership. All listed roles are required.
- `auth.Current(r.Context())` returns the identity and a presence flag. Use
  `id.Can("reports:publish")` and `id.HasRole("admin")` in the handler.
- `auth.Subject(r.Context())` returns the canonical username and a presence
  flag. Check ownership or tenant membership before returning individual records.

Generated CRUD routes stay public until you wrap their handlers. Role and
permission names match exactly. A role named `admin` has only the permissions
you give it. The session service copies the role map on construction. Use
the same policy across instances. Remove obsolete role assignments before
removing role definitions. Unknown roles prevent login and session use.

## Browser requests

Use HTTPS in production. Send JSON with `Content-Type: application/json`.
All writes, including login and logout, require `X-Shanraq-Request: 1` and
pass through Go's cross-origin protection. Keep GET, HEAD and OPTIONS
read-only. Preserve the public Host header at a reverse proxy. Restrict
credentialed CORS to trusted origins.

```js
const response = await fetch("/auth/login", {
  method: "POST",
  headers: { "Content-Type": "application/json", "X-Shanraq-Request": "1" },
  body: JSON.stringify({ username, password })
})
if (!response.ok) throw new Error("Sign-in failed")
```

| Endpoint | Request | Success |
| --- | --- | --- |
| `POST /auth/register` | `username`, `password` when enabled | 201, sign in separately |
| `POST /auth/login` | `username`, `password` | 204, fresh cookie |
| `GET /auth/me` | Session | 200, username, roles and effective permissions |
| `POST /auth/password` | Session, `current_password`, `new_password` | 204, all sessions revoked |
| `POST /auth/logout` | Current cookie if present | 204, cookie cleared |
| `POST /auth/logout-all` | Session | 204, all sessions revoked |

Usernames are trimmed and lowercased. Use 3–64 ASCII letters, digits, dots,
underscores or hyphens, starting with a letter or digit. Passwords must
contain at least 15 Unicode code points, include a non-whitespace character
and fit in 4096 UTF-8 bytes. Password changes require a different password.
The server stores a salted PBKDF2-HMAC-SHA256 hash with 600,000 iterations.

An invalid login or expired session returns 401. A denied operation returns
403. An existing username or concurrent account change returns 409. Invalid
account fields return 422. The service limits registration, login and password
changes together to ten requests per username per one-minute window and four
concurrent attempts per service. It tracks at most 4,096 usernames per window.
When limited, clients receive 429. Add shared abuse controls across replicas.

## Manage access from trusted code

After verifying that the operator can grant these privileges, replace the
account's roles and direct permissions together.

```go
err := sessions.SetAccess(ctx, "sam", auth.Access{
    Roles:       []string{"member"},
    Permissions: []string{"reports:publish"},
})
if err != nil {
    return err
}
```

Sam can now read and publish reports after signing in again. Pass
`auth.Access{}` to remove every grant. The API rejects extra fields such
as `roles` during registration. Administrative operations have no public
HTTP endpoints.

- `SetDisabled(ctx, username, true)` blocks login. Pass `false` to re-enable it.
- `ResetPassword(ctx, username, password)` requires your application to verify
  the user's identity independently before calling it.
- `RevokeAll(ctx, username)` ends all browser sessions for that account.

These operations, password changes and `SetAccess` invalidate all existing
sessions. Account revisions prevent a stale password check from creating
a valid session. On `auth.ErrConflict`, review the latest state before retrying.
[Bearer tokens](runtime.md#bearer-tokens) have separate permissions and
lifetimes. When disabling an account or changing access, also call
`tokens.RevokeSubject(ctx, subject)` with the exact subject used at issuance.
Check errors from both operations. The two operations commit independently.

## Persistence and expiry

New applications include the sessions migration. For an existing Shanraq
application with the runtime schema, copy
[000000_sessions.up.sql](../postgres/migrations/000000_sessions.up.sql)
into `migrations/`. Keep applied migrations unchanged. Run `shnrq migrate > migrate.sql`,
review it, then [apply it with psql](runtime.md). Supply an application-owned
`*sql.DB` and PostgreSQL driver. The framework imports only the Go standard library.

Each successful login replaces the presented session with a random 32-byte
secret in a `__Host-shanraq` cookie with `Secure`, `HttpOnly`, `SameSite=Lax`
and `Path=/`. Only the SHA-256 digest is stored on the server. Never log
credentials, cookies or authorization headers. By default sessions expire
after 30 minutes of inactivity or 12 hours total, whichever comes first.
Schedule `sessions.Prune(ctx)` periodically to delete expired rows. Expired
sessions are rejected even before cleanup runs.

See the [browser example](../examples/accounts/) and OWASP guidance on
[session management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
and [CSRF prevention](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html).
