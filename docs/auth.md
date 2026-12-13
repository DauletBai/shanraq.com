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
| `POST /auth/login` | `username`, `password`, fresh `code` when enrolled | 204, fresh cookie |
| `GET /auth/me` | Session | 200, username, roles and effective permissions |
| `POST /auth/password` | Session, `current_password`, `new_password`, fresh `code` when enrolled | 204, all sessions revoked |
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
When limited, clients receive 429. Use [shared rate limits](ratelimit.md) across replicas.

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

New projects include the three account prerequisites below and a separate
[notifications migration](notifications.md#configure-delivery). **Before upgrading** a
PostgreSQL application, add any missing files from the following list to
`migrations/` in order. The updated session store requires all three even when
authenticator enrollment is disabled.

1. [000000_runtime.up.sql](../postgres/migrations/000000_runtime.up.sql)
2. [000000_sessions.up.sql](../postgres/migrations/000000_sessions.up.sql)
3. [000000_sessions_security.up.sql](../postgres/migrations/000000_sessions_security.up.sql)

Keep applied migrations unchanged. Run `shnrq migrate > migrate.sql`,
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

## Account security

The [accounts demo](../examples/accounts/) creates a new key and a private
mail folder at startup. Use a disposable address such as `sam@example.test`.
Open the folder shown under **Recovery email** and copy the code from the newest
message into the same browser. The server deletes the folder on a graceful
shutdown. A crash may leave temporary files behind.

### Configure your application

Generate a random 32-byte key once, for example with `openssl rand -base64 32`.
Keep the key outside the database and source tree. Use the same value on all
instances and across restarts. Losing or changing the key without re-encrypting
existing secrets prevents users from validating their authenticator codes.
Keep tested backups of the key. Use a different key per deployment.
Use [shanraq.com/config](production.md#credentials) for required credentials.
The following example uses authenticated SMTP.

```go
secret, err := config.LoadSecret("SHANRAQ_SECURITY_KEY")
if err != nil {
    return err
}
password, err := config.LoadSecret("SMTP_PASSWORD")
if err != nil {
    return err
}
key, err := base64.StdEncoding.DecodeString(secret.Reveal())
if err != nil || len(key) != 32 {
    return errors.New("missing or invalid account security key")
}
mailer := auth.SMTP{
    Address:  os.Getenv("SMTP_ADDRESS"),
    From:     os.Getenv("SMTP_FROM"),
    Username: os.Getenv("SMTP_USERNAME"),
    Password: password.Reveal(),
}
sessions, err := auth.NewSessions(auth.NewPostgresStore(db), auth.SessionOptions{
    SecurityKey: key,
    SendMail:    mailer.Send,
})
if err != nil {
    return err
}
sessions.Register(mux)
```

Use a host and port such as `smtp.example.com:465` for implicit TLS.
The built-in transport verifies the server certificate and supports SMTP
PLAIN authentication inside TLS. For a different delivery service, supply
`func(context.Context, auth.Mail) error`. Honor the deadline, support
concurrent calls and protect `Mail.Code` as a credential. Keep request
bodies, setup keys, tickets and mail contents out of logs.

Omitting `SecurityKey` disables enrollment and recovery routes. Sign-in
still requires a valid second factor on enrolled accounts. Omitting
`SendMail` disables email routes. Devices and activity are always available.

### Pair or remove an authenticator

These calls use JSON and the same `X-Shanraq-Request: 1` header as login.

1. While signed in, send `password` to `POST /auth/mfa/start`. Enter the
   returned Base32 `secret` into a time-based authenticator. Retain the
   opaque `ticket` in memory.
2. Within five minutes, send `ticket` and the six-digit string `code` to
   `POST /auth/mfa/confirm` from the same session. Save the returned
   `recovery_code` offline. It is shown once. All sessions end.
3. Send `username`, `password` and a fresh `code` to `POST /auth/login`.
   Correct credentials without a required code return 401 with
   `mfa_required`. If you just confirmed setup, wait for the next code.
4. To disable the factor while signed in, send `password` and a fresh
   `code` to `POST /auth/mfa/disable`. If the authenticator is lost, send
   `username`, `password` and the saved recovery code in `code` to
   `POST /auth/mfa/recover`. Both paths invalidate sessions and remove
   the factor and its recovery code. Sign in again and pair a replacement.

The implementation uses [RFC 6238](https://www.rfc-editor.org/rfc/rfc6238.html)
with SHA-1, six digits and 30-second intervals. It accepts one adjacent
interval on either side for clock drift. Each account accepts a time step
only once, including concurrent requests. Keep server clocks synchronized.
The store holds an AES-256-GCM encrypted authenticator secret and a SHA-256
digest of the high-entropy recovery code.

### Verify an address and reset a password

| Request | JSON fields | Result |
| --- | --- | --- |
| `POST /auth/email/start` | `email`, `password`, fresh `code` if enrolled | 202, verification sent |
| `POST /auth/email/confirm` | `token` from the message, same session | 204, address verified, sessions revoked |
| `POST /auth/forgot` | `username` | 202, generic response |
| `POST /auth/reset` | `username`, `token`, `new_password` | 204, sessions revoked, MFA preserved |

An address changes only after confirmation. Tokens expire after 15 minutes.
Each token is bound to a purpose and an account revision. Successful use
invalidates outstanding tokens for that account. Submit tokens in request
bodies. Password recovery never signs the user in.

The forgot endpoint starts bounded background work with a 15-second
deadline. Unknown, disabled, unverified and throttled accounts receive the
same HTTP response. The service allows up to four concurrent reset requests
and ten per username per minute per process. Delivery is best effort and
can be interrupted by process shutdown. Apply shared rate limits before
public deployment. See the [OWASP recovery guide](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html).

### Review devices and activity

`GET /auth/security` returns the verified `email`, the `mfa` flag, active
`devices` and the 50 most recent `events` for the signed-in account.
Each device has an opaque ID, browser label, start time, last activity time
and a flag for the current session. Labels are hints from the browser.
Existing sessions receive a generic label and migration timestamps.

Send `DELETE /auth/devices/{id}` with the write header to sign out another
session. An unknown ID, another user's ID or the current ID returns 404.
Use `POST /auth/logout` to sign out the current browser.

Events record actions and timestamps for account creation, login attempts,
credential and access changes, recovery and sign-outs. This is best-effort
account history. A write failure logs a generic error and does not undo
an account change. Use a separate durable audit system for compliance.
The memory store keeps 50 events per user. Schedule
`sessions.PurgeEvents(ctx, cutoff)` to enforce your PostgreSQL retention policy.
