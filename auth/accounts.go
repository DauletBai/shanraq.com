package auth

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrUserExists   = errors.New("auth: username taken")
	ErrUsername     = errors.New("auth: invalid username")
	ErrPassword     = errors.New("auth: password must contain at least 15 characters and at most 4096 bytes")
	ErrAccess       = errors.New("auth: invalid role or permission")
	ErrConflict     = errors.New("auth: account changed concurrently")
	usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,63}$`)
)

// Access is assigned by trusted application code. Permissions are direct grants.
type Access struct {
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
}

// Identity contains the effective permissions for the current request.
type Identity struct {
	Username string `json:"username"`
	Access
}

func (i Identity) Can(permission string) bool {
	return permission != "" && slices.Contains(i.Permissions, permission)
}

func (i Identity) HasRole(role string) bool {
	return role != "" && slices.Contains(i.Roles, role)
}

// SessionOptions defines the application policy. Registration is off by default.
type SessionOptions struct {
	Roles map[string][]string
	// DefaultRoles applies only to new accounts. Use least-privileged roles.
	DefaultRoles      []string
	AllowRegistration bool
	Lifetime          time.Duration
	IdleTimeout       time.Duration
}

// Sessions shares a store and a fixed role policy across HTTP handlers.
type Sessions struct {
	store    SessionStore
	options  SessionOptions
	now      func() time.Time
	attempts attemptLimiter
}

func validGrant(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

func unique(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

// NewSessions defaults to twelve hours total and thirty minutes of inactivity.
func NewSessions(store SessionStore, options SessionOptions) (*Sessions, error) {
	if store == nil {
		return nil, errors.New("auth: missing session store")
	}
	if options.Lifetime == 0 {
		options.Lifetime = 12 * time.Hour
	}
	if options.IdleTimeout == 0 {
		options.IdleTimeout = min(options.Lifetime, 30*time.Minute)
	}
	if options.IdleTimeout < time.Second || options.IdleTimeout > options.Lifetime {
		return nil, errors.New("auth: invalid session timeouts")
	}
	roles := make(map[string][]string, len(options.Roles))
	for name, grants := range options.Roles {
		if !validGrant(name) {
			return nil, ErrAccess
		}
		for _, grant := range grants {
			if !validGrant(grant) {
				return nil, ErrAccess
			}
		}
		roles[name] = unique(grants)
	}
	for _, role := range options.DefaultRoles {
		if _, ok := roles[role]; !ok {
			return nil, ErrAccess
		}
	}
	options.DefaultRoles = unique(options.DefaultRoles)
	options.Roles = roles
	return &Sessions{store: store, options: options, now: time.Now}, nil
}

func canonical(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func passwordHash(password string) (string, error) {
	if len(password) > 4096 || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 || strings.TrimSpace(password) == "" {
		return "", ErrPassword
	}
	return HashPassword(password)
}

// CreateUser creates an account with the configured default roles and no direct grants.
func (s *Sessions) CreateUser(ctx context.Context, username, password string) error {
	username = canonical(username)
	if !usernamePattern.MatchString(username) {
		return ErrUsername
	}
	hash, err := passwordHash(password)
	if err != nil {
		return err
	}
	return s.store.create(ctx, account{Username: username, Hash: hash, Revision: 1, Access: Access{Roles: s.options.DefaultRoles}})
}

func (s *Sessions) change(ctx context.Context, username string, apply func(*account)) error {
	a, err := s.store.load(ctx, canonical(username))
	if err != nil {
		return err
	}
	apply(&a)
	return s.store.replace(ctx, a)
}

// SetAccess replaces all direct grants and roles and revokes existing sessions.
func (s *Sessions) SetAccess(ctx context.Context, username string, access Access) error {
	for _, role := range access.Roles {
		if _, ok := s.options.Roles[role]; !ok {
			return ErrAccess
		}
	}
	for _, grant := range access.Permissions {
		if !validGrant(grant) {
			return ErrAccess
		}
	}
	return s.change(ctx, username, func(a *account) { a.Access = Access{unique(access.Roles), unique(access.Permissions)} })
}

// SetDisabled changes login eligibility and invalidates all browser sessions.
func (s *Sessions) SetDisabled(ctx context.Context, username string, disabled bool) error {
	return s.change(ctx, username, func(a *account) { a.Disabled = disabled })
}

// RevokeAll signs the user out on every device.
func (s *Sessions) RevokeAll(ctx context.Context, username string) error {
	return s.change(ctx, username, func(*account) {})
}

// ResetPassword is for trusted recovery flows after independent identity verification.
func (s *Sessions) ResetPassword(ctx context.Context, username, password string) error {
	hash, err := passwordHash(password)
	if err != nil {
		return err
	}
	return s.change(ctx, username, func(a *account) { a.Hash = hash })
}

// Prune removes expired sessions. Schedule this for persistent stores.
func (s *Sessions) Prune(ctx context.Context) (int64, error) {
	return s.store.prune(ctx, s.now())
}

func (s *Sessions) identity(a account) (Identity, error) {
	grants := slices.Clone(a.Permissions)
	for _, role := range a.Roles {
		permissions, ok := s.options.Roles[role]
		if !ok {
			return Identity{}, ErrInvalid
		}
		grants = append(grants, permissions...)
	}
	return Identity{a.Username, Access{slices.Clone(a.Roles), unique(grants)}}, nil
}
