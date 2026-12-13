# File storage

Start `go run ./examples/accounts` from the framework checkout and open
[localhost:8082](http://localhost:8082/). Create a disposable account, open
**My files** and upload a JPEG, PNG, PDF or UTF-8 text file. Try the following
checks with a second browser or private window.

1. Upload a private file. The normal download requires the owner's session.
2. Choose **Temporary link** and copy the URL. Anyone with the link can use it
   for five minutes.
3. Select **Public** for a new upload. Its **Public link** works without a
   session until you delete the file.
4. Delete the files and try the links again. Both return 404.

The demo uses a temporary local directory, an in-memory catalog and a new
signing key on each start. Graceful shutdown removes the demo files. A
crash may leave temporary files behind. Use disposable data only.

## Set up a persistent store

New applications include the file migration. In an existing application,
apply the [accounts migrations](auth.md#persistence-and-expiry) and copy
[000000_user_storage.up.sql](../postgres/migrations/000000_user_storage.up.sql)
to `migrations/`. Leave applied migrations intact. Run `shnrq migrate > migrate.sql`,
review the SQL and [apply it](runtime.md#postgresql).

The catalog stores the owner, random ID, original name, MIME type, byte
count, visibility, dimensions and creation time. The backend stores the
original bytes under a server-generated key. Every application instance
must use the same catalog, storage location and signing key. Back up the
catalog and objects together. Changing backends requires copying the
objects with their keys intact.

The following function assumes an existing mux, sessions and PostgreSQL
pool. Call it once at startup. The caller owns the disk and closes it after
the HTTP server stops.

```go
func registerFiles(mux *http.ServeMux, sessions *auth.Sessions, db *sql.DB, key []byte) (*storage.Local, error) {
    disk, err := storage.NewLocal("./data/uploads")
    if err != nil {
        return nil, err
    }
    files, err := storage.New(disk, storage.NewPostgresCatalog(db), storage.Options{
        MaxBytes:   8 << 20,
        MaxPixels:  12_000_000,
        SigningKey: key,
        LinkTTL:    5 * time.Minute,
    })
    if err != nil {
        disk.Close()
        return nil, err
    }
    files.Register(mux, sessions)
    return disk, nil
}
```

Use a dedicated directory outside the web root, writable only by the
application. The local backend uses `os.Root`, private file modes and a hard
link to publish each complete file without overwriting an existing one.
The filesystem must support hard links. Never expose this directory with
a static file server. Both visibility levels use application routes.

For temporary links, supply 32 random bytes from a secret store, independent
of the account encryption key. Omit `SigningKey` to disable link creation
and redemption. The default lifetime is five minutes. Configure one second
to 24 hours. Rotating the key invalidates every existing temporary link.
Do not log signed URLs or query strings. A link authorizes downloads until
expiry or deletion, even after the owner signs out. Always serve downloads
over HTTPS in production.

## S3-compatible storage

Use a private bucket and a regional HTTPS endpoint. The application
credentials need object read, write and delete access for the `private/`
and `public/` prefixes. Keep credentials in deployment configuration.
Use a bucket dedicated to this application.

```go
func bucket() (storage.Backend, error) {
    return storage.NewS3(storage.S3Config{
        Endpoint:     os.Getenv("S3_ENDPOINT"),
        Bucket:       os.Getenv("S3_BUCKET"),
        Region:       os.Getenv("S3_REGION"),
        AccessKey:    os.Getenv("S3_ACCESS_KEY"),
        SecretKey:    os.Getenv("S3_SECRET_KEY"),
        SessionToken: os.Getenv("S3_SESSION_TOKEN"),
    })
}
```

Pass the returned backend to `storage.New` with the same catalog and options.
Use an origin like `https://s3.eu-central-1.amazonaws.com` with no bucket
in the URL. Requests use path-style addressing by default. Set
`VirtualHost: true` for bucket-prefixed DNS names. Configure a matching
certificate, region and endpoint. Redirects are not followed.

The adapter signs single-object requests with
[AWS Signature Version 4](https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html).
The provider must support [conditional PUT with If-None-Match](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutObject.html).
The session token is optional. Refresh temporary credentials through your
application configuration. Downloads go through Shanraq, including public
and shared links. No bucket ACL changes are required. With bucket versioning
or retention enabled, a delete may leave historical object versions.

## HTTP routes and permissions

Assign grants through [session roles](auth.md#manage-access-from-trusted-code).
All writes require the `X-Shanraq-Request: 1` header and pass through the
session origin check. The signed-in account supplies the owner. A missing
file and another account's private file both return 404.

| Route | Access | Result |
| --- | --- | --- |
| `POST /files` | `files:write` | 201, private file metadata |
| `POST /files?visibility=public` | `files:write` and `files:publish` | 201, public file metadata |
| `GET /files` | `files:read` | Up to 20 owned files, newest first |
| `GET /files/{id}` | Owner with `files:read` | Original attachment, supports byte ranges |
| `GET /files/{id}/preview` | Owner with `files:read` | PNG thumbnail for an image |
| `POST /files/{id}/link` | Owner with `files:read` and `files:share` | Relative URL and `expires_at` |
| `DELETE /files/{id}` | Owner with `files:write` | 204, bytes and metadata removed |
| `GET /public/files/{id}` | Anyone | Public attachment only |
| `GET /shared/files/{id}?expires=…&signature=…` | Valid signed URL | Attachment until expiry |

Use the optional `next` string from the list as `GET /files?before=...`.
Submit exactly one multipart part named `file`. Let the browser set the
multipart boundary.

```js
const body = new FormData()
body.append("file", input.files[0])
const response = await fetch("/files", {
  method: "POST",
  headers: { "X-Shanraq-Request": "1" },
  body
})
if (!response.ok) throw new Error("Upload failed")
const file = await response.json()
```

The Go methods `Upload`, `List`, `Download`, `TemporaryURL` and `Delete`
accept an explicit owner. When using them directly, enforce permissions
in trusted application code and derive the owner from the authenticated
identity.

## File limits and previews

The default limit is 8 MiB per file. The maximum configurable limit is
64 MiB. A request also has a 32 KiB allowance for multipart framing.
This implementation buffers each file in memory and uses a single S3 PUT.
Choose concurrency limits and per-account quotas for your deployment.

The extension must match the detected content. PNG and JPEG files must
decode successfully. The pixel limit defaults to 12 million and can be
raised to 16 million. Each side is limited to 16,384 pixels. PDF checks
cover the file signature and end marker. Text must be UTF-8 without NUL
bytes. Narrow the allowlist with, for example,
`AllowedTypes: []string{"image/jpeg", "image/png"}`. These checks cannot
detect malicious documents. Consider quarantine and scanning for untrusted
files as described in the [OWASP upload guide](https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html).

`storage.Thumbnail(data, edge)` accepts an edge from 1 to 2,048 pixels
and returns a PNG with preserved aspect ratio and alpha. Previews never
upscale. The HTTP preview uses a 320-pixel edge. Original downloads preserve
the uploaded bytes and metadata. Previews discard metadata and use the
encoded orientation without applying EXIF rotation.

Storage and PostgreSQL do not share a transaction. A failed catalog insert
triggers a best-effort object removal. Deletion removes the object first
and then its catalog record. Retry interrupted deletes and reconcile unused
objects or stale records after failures.
