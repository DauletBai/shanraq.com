// Package mail renders localized messages and delivers them over SMTP.
package mail

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Content is a rendered notification. Text is the plain alternative to HTML.
type Content struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
	HTML    string `json:"html,omitempty"`
}

type Message struct {
	To string
	Content
}

// ValidAddress accepts a single bare address without a display name.
func ValidAddress(value string) bool {
	if len(value) > 254 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && addr.Name == ""
}

func (c Content) Validate() error {
	if strings.TrimSpace(c.Subject) == "" || len(c.Subject) > 400 || strings.IndexFunc(c.Subject, unicode.IsControl) >= 0 || strings.TrimSpace(c.Text) == "" || !utf8.ValidString(c.Subject) || !utf8.ValidString(c.Text) || !utf8.ValidString(c.HTML) || strings.ContainsRune(c.Text, 0) || strings.ContainsRune(c.HTML, 0) {
		return errors.New("mail: invalid subject or body")
	}
	return nil
}

func quoted(w io.Writer, body string) error {
	enc := quotedprintable.NewWriter(w)
	if _, err := io.WriteString(enc, body); err != nil {
		return err
	}
	return enc.Close()
}

// Encode writes a single-recipient MIME message with a plain-text fallback.
func (m Message) Encode(w io.Writer, from string) error {
	if !ValidAddress(from) || !ValidAddress(m.To) {
		return errors.New("mail: invalid address")
	}
	if err := m.Validate(); err != nil {
		return err
	}
	subject := mime.BEncoding.Encode("UTF-8", m.Subject)
	if subject != m.Subject && len(subject) > 67 {
		subject = "\r\n " + strings.ReplaceAll(subject, " ", "\r\n ")
	}
	if _, err := fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n", from, m.To, subject, time.Now().Format(time.RFC1123Z)); err != nil {
		return err
	}
	if m.HTML == "" {
		if _, err := io.WriteString(w, "Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n"); err != nil {
			return err
		}
		return quoted(w, m.Text)
	}
	parts := multipart.NewWriter(w)
	if _, err := fmt.Fprintf(w, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", parts.Boundary()); err != nil {
		return err
	}
	for _, part := range []struct{ kind, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", part.kind+"; charset=UTF-8")
		header.Set("Content-Transfer-Encoding", "quoted-printable")
		out, err := parts.CreatePart(header)
		if err != nil {
			return err
		}
		if err = quoted(out, part.body); err != nil {
			return err
		}
	}
	return parts.Close()
}
