package main

import (
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"os"

	"shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/kz"
	"shanraq.com/mail"
	"shanraq.com/notification"
)

//go:embed messages
var messages embed.FS

type report struct{ Name string }

func registerNotifications(mux *http.ServeMux, sessions *auth.Sessions, folder string) {
	templates, err := fs.Sub(messages, "messages")
	if err != nil {
		panic(err)
	}
	reports, err := mail.Parse[report](templates, "en")
	if err != nil {
		panic(err)
	}
	service := notification.Service{
		Inbox:   notification.NewMemoryInbox(),
		Address: sessions.VerifiedEmail,
		SendMail: func(_ context.Context, msg mail.Message) error {
			f, err := os.CreateTemp(folder, "report-*.eml")
			if err != nil {
				return err
			}
			err = msg.Encode(f, "reports@example.test")
			return errors.Join(err, f.Close())
		},
	}
	notification.Register(mux, sessions, service.Inbox)

	// The loopback demo delivers directly, without a database or real SMTP server.
	mux.Handle("POST /demo/notifications", sessions.Require("reports:read")(shanraq.JSON(200, func(r *http.Request) (mail.Content, error) {
		user, _ := auth.Current(r.Context())
		content, err := reports.Render(kz.Language(r), report{Name: user.Username})
		if err != nil {
			return mail.Content{}, err
		}
		err = service.Deliver(r.Context(), notification.Message{
			Username: user.Username, Key: rand.Text(), Email: true, Content: content,
		})
		return content, err
	})))
}
