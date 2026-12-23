# Email and private notifications

Register `notification.Routes(service.Inbox)` on a [JetHTTP](jethttp.md)
listener with [bearer authentication](auth.md). The verified subject must be
the recipient username. `GET /notifications` accepts one optional positive
`before` cursor. `PUT /notifications/read/{id}` with JSON `{}` marks an item
read and returns 204. Someone else's item returns 404.

See [inbox routes](../notification/inbox.go) and [mail delivery](../mail/).
