package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/smtp"
	"time"
)

// SMTP delivers messages over implicit TLS. Address includes the port.
type SMTP struct {
	Address, From      string
	Username, Password string
}

// Send delivers one message over implicit TLS.
func (m SMTP) Send(ctx context.Context, message Message) error {
	return m.send(ctx, message, nil)
}

func (m SMTP) send(ctx context.Context, message Message, roots *x509.CertPool) error {
	host, _, err := net.SplitHostPort(m.Address)
	if err != nil || host == "" || !ValidAddress(m.From) {
		return errors.New("mail: invalid SMTP configuration")
	}
	var data bytes.Buffer
	if err := message.Encode(&data, m.From); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12}}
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
	if _, err = data.WriteTo(writer); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	// The server acknowledged DATA. A lost QUIT reply cannot undo that
	// acceptance and must not prompt the worker to resend the message.
	_ = client.Quit()
	return nil
}
