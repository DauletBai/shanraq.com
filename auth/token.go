package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"
)

type Principal struct {
	Subject     string
	Permissions []string
	Expires     time.Time
}

var ErrInvalid = errors.New("auth: invalid token")

// Lookup receives a token digest. Return ErrInvalid for unknown or revoked tokens.
type Lookup func(context.Context, [32]byte) (Principal, error)

// Bearer constructs a JetHTTP authenticator. The lookup must check revocation.
// Only the digest is passed to the lookup.
func Bearer(lookup Lookup, permissions ...string) func(context.Context, string) (string, bool) {
	required := slices.Clone(permissions)
	return func(ctx context.Context, token string) (string, bool) {
		if lookup == nil || ctx.Err() != nil || !ValidTokenFormat(token) {
			return "", false
		}
		p, err := lookup(ctx, sha256.Sum256([]byte(token)))
		if err != nil || ctx.Err() != nil || strings.TrimSpace(p.Subject) == "" || !p.Expires.After(time.Now()) {
			return "", false
		}
		for _, grant := range required {
			if strings.TrimSpace(grant) == "" || !slices.Contains(p.Permissions, grant) {
				return "", false
			}
		}
		return p.Subject, true
	}
}

// ValidTokenFormat checks the encoding only. It does not authenticate a token.
func ValidTokenFormat(token string) bool {
	if len(token) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(b) == 32
}

// Tokens stores only SHA-256 digests in PostgreSQL.
type Tokens struct{ DB *sql.DB }

// Issue must only be called after identity verification, with server-selected grants.
func (s Tokens) Issue(ctx context.Context, p Principal) (string, error) {
	if strings.TrimSpace(p.Subject) == "" || !p.Expires.After(time.Now()) {
		return "", ErrInvalid
	}
	random := make([]byte, 32)
	rand.Read(random)
	token := base64.RawURLEncoding.EncodeToString(random)
	digest := sha256.Sum256([]byte(token))
	permissions, err := json.Marshal(p.Permissions)
	if err != nil {
		return "", err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO shanraq.tokens(digest,subject,permissions,expires_at) VALUES ($1,$2,$3::jsonb,$4)`, digest[:], p.Subject, string(permissions), p.Expires)
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s Tokens) Lookup(ctx context.Context, digest [32]byte) (Principal, error) {
	var p Principal
	var b []byte
	err := s.DB.QueryRowContext(ctx, `SELECT subject,permissions,expires_at FROM shanraq.tokens WHERE digest=$1 AND expires_at>now()`, digest[:]).Scan(&p.Subject, &b, &p.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, ErrInvalid
	}
	if err != nil {
		return Principal{}, err
	}
	err = json.Unmarshal(b, &p.Permissions)
	return p, err
}

//go:embed sql/revoke_subject.sql
var revokeSubjectSQL string

// RevokeSubject removes all bearer tokens for the exact subject used at issuance.
// Applications must authorize this operation before calling it.
func (s Tokens) RevokeSubject(ctx context.Context, subject string) error {
	if strings.TrimSpace(subject) == "" {
		return ErrInvalid
	}
	_, err := s.DB.ExecContext(ctx, revokeSubjectSQL, subject)
	return err
}

func (s Tokens) Revoke(ctx context.Context, token string) error {
	if !ValidTokenFormat(token) {
		return ErrInvalid
	}
	digest := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM shanraq.tokens WHERE digest=$1", digest[:])
	return err
}
