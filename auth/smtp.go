package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// SMTP delivers recovery messages over implicit TLS. Address includes the port.
type SMTP struct {
	Address, From      string
	Username, Password string
}

// Send implements SessionOptions.SendMail. No plaintext fallback is allowed.
func (m SMTP) Send(ctx context.Context, message Mail) error {
	host, _, err := net.SplitHostPort(m.Address)
	if err != nil || host == "" || !validEmail(m.From) || !validEmail(message.To) || strings.ContainsAny(message.Subject+message.Code, "\r\n") {
		return errors.New("auth: invalid mail configuration or message")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", m.Address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if m.Username != "" {
		if err = client.Auth(smtp.PlainAuth("", m.Username, m.Password, host)); err != nil {
			return err
		}
	}
	if err = client.Mail(m.From); err != nil {
		return err
	}
	if err = client.Rcpt(message.To); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\n\r\nEnter this code within 15 minutes:\r\n\r\n%s\r\n\r\nIf you did not request this, ignore this email. Never share this code.\r\n", m.From, message.To, message.Subject, time.Now().Format(time.RFC1123Z), message.Code); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}
