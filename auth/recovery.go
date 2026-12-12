package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"shanraq.com"
)

// Mail contains a sensitive, short-lived code. Deliver it only to To.
type Mail struct {
	To      string
	Subject string
	Code    string
}

func validEmail(value string) bool {
	if len(value) > 254 || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && addr.Name == ""
}

func (s *Sessions) beginEmail(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}](r, 32<<10)
	if err != nil {
		authError(w, r, err)
		return
	}
	if !validEmail(in.Email) {
		reject(w, r, 422, "invalid_email")
		return
	}
	a, err := s.reauth(r, in.Password, in.Code)
	if err != nil {
		authError(w, r, err)
		return
	}
	key, _ := cookieDigest(r)
	token, err := s.issue(a, "verify", in.Email, key, 15*time.Minute)
	if err != nil {
		authError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err = s.options.SendMail(ctx, Mail{in.Email, "Verify your recovery address", token}); err != nil {
		reject(w, r, 503, "delivery_failed")
		return
	}
	s.record(r.Context(), a.Username, "verification_sent")
	w.WriteHeader(http.StatusAccepted)
}

func (s *Sessions) confirmEmail(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Token string `json:"token"`
	}](r, 8192)
	if err != nil {
		authError(w, r, err)
		return
	}
	a, err := s.currentAccount(r)
	if err != nil {
		authError(w, r, err)
		return
	}
	key, _ := cookieDigest(r)
	a.Email, err = s.readTicket(in.Token, "verify", a, key)
	if err != nil {
		authError(w, r, err)
		return
	}
	if err = s.update(r.Context(), a, "email_verified"); err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, "", time.Time{})
}

// Queue bounded work before looking up the account so the HTTP response
// does not depend on whether a mailbox exists or how long delivery takes.
func (s *Sessions) forgot(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Username string `json:"username"`
	}](r, 1024)
	if err != nil {
		authError(w, r, err)
		return
	}
	name := canonical(in.Username)
	if usernamePattern.MatchString(name) && s.mailAttempts.begin(name, s.now()) {
		go func() {
			defer s.mailAttempts.end()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.sendReset(ctx, name); err != nil {
				slog.Error("auth: recovery mail could not be prepared or delivered")
			}
		}()
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Sessions) sendReset(ctx context.Context, name string) error {
	a, err := s.store.load(ctx, name)
	if errors.Is(err, ErrInvalid) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Email == "" || a.Disabled {
		return nil
	}
	code, err := s.issue(a, "reset", "", sha256.Sum256([]byte(a.Hash)), 15*time.Minute)
	if err != nil {
		return err
	}
	if err = s.options.SendMail(ctx, Mail{a.Email, "Reset your password", code}); err != nil {
		return err
	}
	s.record(ctx, name, "reset_sent")
	return nil
}

func (s *Sessions) reset(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Username string `json:"username"`
		Token    string `json:"token"`
		New      string `json:"new_password"`
	}](r, 40<<10)
	if err != nil {
		authError(w, r, err)
		return
	}
	name := canonical(in.Username)
	if !usernamePattern.MatchString(name) {
		authError(w, r, ErrInvalid)
		return
	}
	a, err := s.store.load(r.Context(), name)
	if err != nil {
		authError(w, r, err)
		return
	}
	if _, err = s.readTicket(in.Token, "reset", a, sha256.Sum256([]byte(a.Hash))); err != nil || a.Email == "" {
		authError(w, r, ErrInvalid)
		return
	}
	if !s.attempts.begin(name, s.now()) {
		reject(w, r, 429, "too_many_attempts")
		return
	}
	defer s.attempts.end()
	a.Hash, err = passwordHash(in.New)
	if err == nil {
		err = s.update(r.Context(), a, "password_reset")
	}
	if err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, "", time.Time{})
}
