# Corporate sign-in for Shanraq Admin

This development feature adds an optional OpenID Connect client to a
[composed PostgreSQL workspace](cli.md). Generate with a CLI and module
from the same checkout. The provider handles the first sign-in step.
Shanraq still requires the employee's local authenticator and looks up
permissions in the current company's database.

## Connect one company

1. For manual mappings, create a local account in **Team**. For managed
   accounts, follow [directory setup](#sync-staff-from-a-directory) below.
   Have the member sign in with the
   initial password and enroll an authenticator. Test local recovery before
   enabling corporate sign-in.
2. Register a confidential web client in the organization's identity provider.
   Enable authorization code, PKCE with S256, `openid` and `client_secret_post`.
   Register exactly `https://alpha.localhost:18444/auth/oidc/callback` for
   company `alpha`. Use `https://localhost:18444/auth/oidc/callback` in
   single-company mode. The browser must trust the workspace certificate.
3. Obtain the issuer, HTTPS endpoints, public signing key and its `kid`
   through the provider's trusted administration channel. Confirm the exact
   `sub` issued to this client for each employee. A pairwise subject can
   differ between applications. Never substitute an email or display name.
4. Put the following JSON outside the repository, readable only by the
   workspace service. Replace every example value. The PEM must be a PKIX
   RSA public key of 2048 to 8192 bits. Keep private signing keys with the
   provider. Files over 1 MiB, duplicate properties and unknown settings fail
   startup.

```json
{
  "issuer": "https://identity.example/realms/alpha",
  "authorization_endpoint": "https://identity.example/realms/alpha/authorize",
  "token_endpoint": "https://identity.example/realms/alpha/token",
  "client_id": "alpha-workspace",
  "client_secret": "REPLACE_WITH_CLIENT_SECRET",
  "redirect_uri": "https://alpha.localhost:18444/auth/oidc/callback",
  "keys": {
    "current-key-id": "-----BEGIN PUBLIC KEY-----\nREPLACE_WITH_BASE64\n-----END PUBLIC KEY-----\n"
  },
  "users": {
    "provider-subject-id": "seller"
  }
}
```

With the database, TLS and security settings from `BUSINESS.md` already set,
start the workspace with its secret file.

```sh
ADMIN_ALPHA_OIDC_FILE=/private/alpha/oidc.json ./workspace
```

For a single company use `ADMIN_OIDC_FILE`. Named companies never inherit
this variable. Configure each one separately. Open the registered HTTPS
origin and choose **Sign in with your organization**. The button appears
only on that origin. After the provider redirects back, enter the local
authenticator code. A failed attempt requires a fresh sign-in.

## Protocol and operations

- `auth.Sessions.WithOpenID` wraps the compiled JetHTTP browser handler.
  Use a dedicated account store, a security key, validated HTTPS hosts and
  a separate handler instance per company. `admin.Suite.ServeWithOpenID`
  also checks the callback against the configured local workspace.
- `POST /auth/oidc/start` returns the authorization URL. The same-origin
  request guard applies to all three POSTs. A secure, HTTP-only host cookie
  binds the browser to single-use server state. `GET /auth/oidc/callback`
  consumes that state and exchanges the code on the server. A second
  single-use cookie identifies the pending MFA challenge.
  `POST /auth/oidc/finish` accepts `{"code":"123456"}` and starts an ordinary
  revocable Shanraq session after verifying MFA and the account revision.
  `POST /auth/oidc/cancel` discards an unfinished sign-in.
- The client accepts signed RS256 ID tokens with `alg`, `kid` and optional
  `typ: JWT` headers. It checks the signature, exact issuer, single audience,
  nonce, time bounds and configured subject. It checks `azp` and `at_hash`
  when present. Keep clocks synchronized. Provider groups and roles do
  not grant local permissions. No account is created during sign-in.
- Configure direct HTTPS endpoints without queries or fragments. The token
  endpoint must accept form credentials and return HTTP/1.1 JSON with a
  bearer access token and ID token, within five seconds and 64 KiB. Use
  Content-Length or ordinary chunked framing without extensions or trailers.
  Redirects and compression are unsupported. Tokens are discarded after
  verification. Exclude callback query strings and credentials from logs.
- Keep one process per workspace. Up to 256 pending flows per company
  expire in five minutes or on restart. Restart after editing bindings
  or pinned keys. During manual rotation, pin both trusted keys before
  retiring the old one. Directory changes do not require a restart.
- Password login remains available. Signing out ends the local session only.
  Disable departed members in **Team** and remove their mappings. Removing
  a mapping or disabling a provider account alone leaves existing sessions
  and local password access intact. Never reuse an account for another employee.

## Rotate signing keys

Replace the entire `keys` property with
`"jwks_uri": "https://identity.example/realms/alpha/keys"` for automatic
[signing key rotation](https://openid.net/specs/openid-connect-core-1_0.html#RotateSigKeys).
Only configure a URL supplied through a trusted administration channel.
Each company has its own cache. The client fetches on demand, coalesces
concurrent requests and refreshes on an unknown key ID or expiry. Allow
30 seconds between attempts. Publish new keys before using them. Cached keys
can remain valid for up to five minutes. Restart to discard them immediately.
Expired keys fail closed during provider outages. There is no discovery.

The HTTPS endpoint must return JSON or `application/jwk-set+json` using
the same time and size limits as the token endpoint. Supply at most 64 keys
with distinct key IDs. The client uses public RSA signing keys for RS256
with [unsigned modulus and exponent](https://www.rfc-editor.org/rfc/rfc7518.html#section-6.3.1).

## Sync staff from a directory

Bootstrap a local owner first. Replace the entire `users` property in the
OpenID file with `"directory": true`. Run the initial import before starting
the workspace. Configure a trusted connector to deliver changes through
standard input on each directory event, with a retry queue and failure alerts.
No HTTP administration endpoint or external directory poller is enabled.
This JSON format is specific to Shanraq. It does not implement SCIM or LDAP.

```sh
./workspace -tenant alpha -sync-directory < /private/alpha/changes.json
```

Use the same workspace environment as the server. Omit `-tenant` and set
`"tenant": ""` for the single-company database. Use the issuer and client
from the selected company's configuration. A batch accepts 1–100 changes
and up to 1 MiB. Keep initial credentials out of arguments, logs and Git.
The example shows the input shape. Generate a separate strong random password
per new employee, deliver it privately and ask the employee to change it.

```json
{
  "tenant": "alpha",
  "issuer": "https://identity.example/realms/alpha",
  "client_id": "alpha-workspace",
  "changes": [
    {
      "subject": "provider-subject-id",
      "username": "seller",
      "version": 1,
      "role": "viewer",
      "active": true,
      "initial_password": "REPLACE_WITH_A_UNIQUE_RANDOM_SECRET"
    }
  ]
}
```

- A subject binds to a new username once. Existing accounts, including
  owners, cannot be claimed. Use `viewer` or `editor`. In **Team → Access**,
  grant sections deliberately. New accounts have none. Enroll local MFA
  before corporate login. Provider claims cannot grant owner privileges.
- For updates, omit `initial_password`, keep the same subject and username,
  and increment `version` for that subject. Repeat delivery of the same
  version and state leaves the account and its password untouched.
  Conflicting or older versions and duplicate subjects reject the whole batch.
  A successful operation records changes in **Activity** under `@directory`.
- To offboard, send `"active": false` with a newer version. A role change
  or suspension revokes sessions. An omitted employee stays unchanged.
  Local owners can suspend active staff immediately. An inactive directory
  account requires a newer activation from the connector. Activation retains
  the previous MFA enrollment and section policy. Review them before rehire.
- The provider alone cannot end local sessions or password access. Monitor
  delivery and handle failures promptly. Changing issuer or client requires
  a separate migration. Never reuse a binding for another person.

See [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html#IDTokenValidation),
[PKCE](https://www.rfc-editor.org/rfc/rfc7636.html) and
[OAuth 2.0 Security Best Current Practice](https://www.rfc-editor.org/rfc/rfc9700.html).
