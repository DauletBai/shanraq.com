package auth

import (
	"context"
	"errors"
	"strings"

	"shanraq.com/mail"
)

// SMTP adapts the shared implicit TLS transport to account recovery.
type SMTP mail.SMTP

// Send implements SessionOptions.SendMail. Recovery codes bypass durable jobs.
func (m SMTP) Send(ctx context.Context, message Mail) error {
	if strings.ContainsAny(message.Code, "\r\n") {
		return errors.New("auth: invalid mail code")
	}
	text := "Enter this code within 15 minutes:\n\n" + message.Code + "\n\nIf you did not request this, ignore this email. Never share this code."
	return mail.SMTP(m).Send(ctx, mail.Message{To: message.To, Content: mail.Content{Subject: message.Subject, Text: text}})
}
