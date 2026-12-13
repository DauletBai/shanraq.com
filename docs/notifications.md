# Email and private notifications

Run `go run ./examples/accounts` in the Shanraq checkout. Open
[localhost:8082](http://localhost:8082/), create a test account and expand
**Notifications**. Choose a language, send a sample and open the email
preview. Mark an item as read and reload the page.

The [demo](../examples/accounts/notifications.go) delivers directly to a
memory inbox. To see an email file, verify a disposable address under
**Recovery email**, sign in again and send another sample. Open the newest
`report-*.eml` in the folder shown on the page. The demo never sends mail
outside your machine. A server restart clears the inbox.

## Generate a message

From the root of a generated app, run the following commands.

```sh
shnrq notification report_ready
go test ./internal/notifications/report_ready
```

Import the generated package from your own module, for example
`example.com/shop/internal/notifications/report_ready`. The package embeds
three pairs of files. Each `.txt` file defines a subject and a plain body.
Each `.html` file defines the matching email body. The transport sends
the text first and the HTML second in a
[multipart/alternative message](https://www.rfc-editor.org/rfc/rfc2046.html#section-5.1.4).
It encodes non-ASCII subjects using [RFC 2047](https://www.rfc-editor.org/rfc/rfc2047.html). Edit both files and the
Go `Data` type together. For example, an English text template can contain

```gotemplate
{{define "subject"}}Your report is ready{{end}}
Hello, {{.Name}}!

{{.Detail}}
```

Call `report_ready.Templates()` once at startup. It returns
`*mail.Templates[report_ready.Data]` and an error. Missing pairs, missing
subject definitions and invalid template syntax fail at startup. A render
tries the requested language tag, its base language and the configured
fallback in order. For example, `kk-KZ` tries `kk-kz`, `kk`, then `en`.
Add another language by adding both files and rebuilding. Supply translated
values for dynamic text such as `Detail`.

Only trusted application code should define templates. Pass user input as
ordinary strings. Go's `html/template` escapes the HTML version. The inbox
returns plain text. Render it as text in the browser.

## Configure delivery

New applications include the required migrations. Existing applications
need the [account migrations](auth.md#persistence-and-expiry) followed by
[000000_user_notifications.up.sql](../postgres/migrations/000000_user_notifications.up.sql).
Copy missing files to `migrations/`, run `shnrq migrate > migrate.sql`,
review the script and [apply it with psql](runtime.md#postgresql).

Use the same database for sessions, inbox storage and jobs. The following
function assumes an application-owned pool, a configured session service
and an SMTP transport. Run the worker under your application's cancellation
context in a separate goroutine or process.

```go
func configure(mux *http.ServeMux, db *sql.DB, sessions *auth.Sessions, smtp mail.SMTP) queue.Worker {
    service := notification.Service{
        Inbox:    notification.NewPostgresInbox(db),
        Address:  sessions.VerifiedEmail,
        SendMail: smtp.Send,
    }
    notification.Register(mux, sessions, service.Inbox)
    return queue.Worker{
        DB: db,
        Handlers: map[string]queue.Handler{
            notification.Kind: service.Handle,
        },
    }
}
```

Start polling with `worker.Run(ctx, time.Second)`. For a worker-only process,
construct the service and handler map without registering HTTP endpoints.
Use `mail.SMTP{Address: hostPort, From: sender, Username: user, Password: password}`
with an implicit TLS endpoint and credentials from application configuration.
The transport verifies the server certificate. Each call has a 15-second
deadline bounded by the worker context. Alternatively, supply your own
`func(context.Context, mail.Message) error` as `SendMail`.

## Publish in a transaction

Choose a stable event key for each business event. Supply the canonical
account username from trusted application state. Use the same transaction
as the business update. The caller controls commit and rollback.

```go
func publish(ctx context.Context, tx *sql.Tx, templates *mail.Templates[report_ready.Data],
    username, locale, eventKey string, data report_ready.Data) error {
    content, err := templates.Render(locale, data)
    if err != nil {
        return err
    }
    msg := notification.Message{
        Username: username,
        Key:      eventKey,
        Email:    true,
        Content:  content,
    }
    job, err := msg.Job()
    if err != nil {
        return err
    }
    job.MaxAttempts = 5
    _, err = queue.Enqueue(ctx, tx, job)
    return err
}
```

The worker adds the inbox item first. With `Email: true`, it then resolves
the account's current verified address. An absent address or a disabled
account skips SMTP. Leave `Email` false for inbox-only delivery. Use
`service.Deliver(ctx, msg)` for immediate delivery with a nonempty key.

The queue persists the rendered text and HTML. Apply appropriate database
access and retention policies. Never enqueue passwords, verification codes,
session secrets or recovery messages. Account recovery uses the direct
`auth.SMTP` adapter.

### Retries and recurring jobs

- A nonempty key deduplicates jobs per username while the keyed job exists.
  Reuse the same key only for the same content and recipient. The inbox
  preserves an item's read state across delivery attempts.
- A delivery error returns to the [queue worker](runtime.md#workers-and-schedules).
  By default the worker allows five attempts with increasing delays. Once
  SMTP accepts the message, the inbox records a delivery timestamp. The
  transport treats a successful final DATA reply as acceptance even if the
  QUIT reply is lost ([RFC 5321, section 4.1.1.10](https://www.rfc-editor.org/rfc/rfc5321#section-4.1.1.10)).
  A lost DATA reply or a crash before recording acceptance can still cause
  a duplicate email.
- To schedule a recurring reminder, leave `Message.Key` empty, call
  `msg.Job()` and pass the resulting job to
  `scheduler.Task{Name: "sam-daily", Every: 24 * time.Hour, Job: job}`.
  Use a unique task name per recipient. The scheduler keys each time slot,
  and the inbox uses the resulting job ID. The rendered body stays the same
  for each slot. Schedule a separate producer for fresh report data.

## Read the private inbox

| Request | Result |
| --- | --- |
| `GET /notifications` | Up to 20 newest items and an optional `next` cursor |
| `GET /notifications?before=42` | Older items, excluding the cursor |
| `POST /notifications/42/read` | 204 and a stable read timestamp |

Both endpoints require a browser session. Send `X-Shanraq-Request: 1` on the
POST. Unknown and foreign IDs return 404. IDs and cursors are decimal strings.
The signed-in username determines ownership. The framework registers no
public publishing endpoint.
