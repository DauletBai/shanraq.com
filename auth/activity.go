package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"shanraq.com"
)

// Device represents one active sign-in. ID is independent of the cookie.
type Device struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Started  time.Time `json:"started_at"`
	LastSeen time.Time `json:"last_seen"`
	Current  bool      `json:"current"`
}

// Event is a security action on the account. It never includes request data.
type Event struct {
	Action string    `json:"action"`
	At     time.Time `json:"at"`
}

type securityOverview struct {
	MFA     bool     `json:"mfa"`
	Email   string   `json:"email"`
	Devices []Device `json:"devices"`
	Events  []Event  `json:"events"`
}

// Keep only coarse display hints. A browser label is not proof of identity.
func deviceLabel(agent string) string {
	browser, platform := "Browser", ""
	for _, hint := range [][2]string{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(agent, hint[0]) {
			browser = hint[1]
			break
		}
	}
	for _, os := range []string{"iPhone", "iPad", "Android", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(agent, os) {
			platform = " on " + os
			break
		}
	}
	return browser + platform
}

func (s *Sessions) record(ctx context.Context, name, action string) {
	if name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.store.appendEvent(ctx, name, Event{action, s.now().UTC()}); err != nil {
		slog.Error("auth: account event could not be saved", "action", action)
	}
}

// PurgeEvents removes account history older than the application's retention cutoff.
func (s *Sessions) PurgeEvents(ctx context.Context, before time.Time) (int64, error) {
	return s.store.purgeEvents(ctx, before)
}

func (s *Sessions) currentAccount(r *http.Request) (account, error) {
	state := r.Context().Value(sessionKey{}).(requestSession)
	a, err := s.store.load(r.Context(), state.identity.Username)
	if err != nil {
		return account{}, err
	}
	if a.Disabled || a.Revision != state.revision {
		return account{}, ErrInvalid
	}
	return a, nil
}

func (s *Sessions) overview(r *http.Request) (securityOverview, error) {
	var out securityOverview
	a, err := s.currentAccount(r)
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			return out, &shanraq.Problem{Status: 401, Code: "unauthorized"}
		}
		return out, err
	}
	out.MFA = a.Factor != ""
	out.Email = a.Email
	key, _ := cookieDigest(r)
	out.Devices, err = s.store.devices(r.Context(), a.Username, key, s.now())
	if err != nil {
		return out, err
	}
	out.Events, err = s.store.events(r.Context(), a.Username)
	return out, err
}

func (s *Sessions) disconnect(w http.ResponseWriter, r *http.Request) {
	name, _ := Subject(r.Context())
	key, _ := cookieDigest(r)
	err := s.store.disconnect(r.Context(), name, r.PathValue("id"), key)
	if errors.Is(err, ErrInvalid) {
		reject(w, r, 404, "device_not_found")
		return
	}
	if err != nil {
		authError(w, r, err)
		return
	}
	s.record(r.Context(), name, "device_revoked")
	w.WriteHeader(http.StatusNoContent)
}
