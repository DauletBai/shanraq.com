// Package notification delivers a private inbox item and optional email through queue.Worker.
package notification

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"shanraq.com/mail"
	"shanraq.com/queue"
)

const Kind = "shanraq.notification"

// Message contains rendered content. Use a stable Key per business event and recipient.
type Message struct {
	Username string       `json:"username"`
	Key      string       `json:"key,omitempty"`
	Email    bool         `json:"email"`
	Content  mail.Content `json:"content"`
}

func (m Message) validate() error {
	if m.Username == "" || m.Username != strings.ToLower(strings.TrimSpace(m.Username)) || len(m.Username) > 64 || len(m.Key) > 256 || !utf8.ValidString(m.Username+m.Key) || strings.ContainsRune(m.Username+m.Key, 0) {
		return errors.New("notification: invalid recipient or key")
	}
	return m.Content.Validate()
}

// Job produces a transactional queue job. Leave Key empty for scheduler.Task.
func (m Message) Job() (queue.Job, error) {
	if err := m.validate(); err != nil {
		return queue.Job{}, err
	}
	job := queue.Job{Kind: Kind, Payload: m}
	if m.Key != "" {
		job.Key = fmt.Sprintf("%s:%x", Kind, sha256.Sum256([]byte(m.Username+"\x00"+m.Key)))
	}
	return job, nil
}

// Service resolves the verified email address at delivery time. An empty
// address leaves the item in the inbox without attempting SMTP.
type Service struct {
	Inbox    Inbox
	Address  func(context.Context, string) (string, error)
	SendMail func(context.Context, mail.Message) error
}

// Handle is a queue.Handler. The same job ID survives retries.
func (s Service) Handle(ctx context.Context, d queue.Delivery) error {
	var m Message
	if d.Kind != Kind || d.ID <= 0 || json.Unmarshal(d.Payload, &m, json.RejectUnknownMembers(true)) != nil {
		return errors.New("notification: invalid delivery")
	}
	key := fmt.Sprintf("job:%d", d.ID)
	if m.Key != "" {
		key = "event:" + m.Key
	}
	return s.deliver(ctx, m, key)
}

// Deliver sends immediately. Use Job and queue.Enqueue for durable retries.
func (s Service) Deliver(ctx context.Context, m Message) error {
	if m.Key == "" {
		return errors.New("notification: direct delivery requires an event key")
	}
	return s.deliver(ctx, m, "event:"+m.Key)
}

func (s Service) deliver(ctx context.Context, m Message, key string) error {
	if err := m.validate(); err != nil {
		return err
	}
	if s.Inbox == nil || m.Email && (s.Address == nil || s.SendMail == nil) {
		return errors.New("notification: missing inbox or email configuration")
	}
	pending, err := s.Inbox.put(ctx, m.Username, key, Item{Subject: m.Content.Subject, Text: m.Content.Text})
	if err != nil || !pending || !m.Email {
		return err
	}
	address, err := s.Address(ctx, m.Username)
	if err != nil {
		return errors.New("notification: address lookup failed")
	}
	if address == "" {
		return nil
	}
	if !mail.ValidAddress(address) {
		return errors.New("notification: invalid delivery address")
	}
	if err = s.SendMail(ctx, mail.Message{To: address, Content: m.Content}); err != nil {
		// Worker errors may be logged. Do not expose addresses or message bodies.
		return errors.New("notification: email delivery failed")
	}
	return s.Inbox.sent(ctx, m.Username, key)
}
