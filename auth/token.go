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
	"net/http"
	"slices"
	"strings"
	"time"

	"shanraq.com"
)

type Principal struct {
	Subject     string
	Permissions []string
	Expires     time.Time
}

type subjectKey struct{}
type bearerKey struct{}

// BearerID identifies the token verified by Require for this request.
// It is a digest, never a credential or a substitute for authorization.
func BearerID(ctx context.Context) ([32]byte, bool) {
	id, ok := ctx.Value(bearerKey{}).([32]byte)
	return id, ok
}

// Subject returns the subject authenticated by bearer or session middleware.
func Subject(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(subjectKey{}).(string)
	return id, ok
}

var ErrInvalid = errors.New("auth: invalid token")

// Lookup receives a token digest. Return ErrInvalid for unknown or revoked tokens.
type Lookup func(context.Context, [32]byte) (Principal, error)

// Require checks the bearer token and every requested permission on every call.
func Require(lookup Lookup, permissions ...string) func(http.Handler) http.Handler {
	required := slices.Clone(permissions)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			deny := func() {
				w.Header().Set("WWW-Authenticate", "Bearer")
				shanraq.WriteError(w, r, &shanraq.Problem{Status: 401, Code: "unauthorized"})
			}
			headers := r.Header.Values("Authorization")
			if len(headers) != 1 {
				deny()
				return
			}
			scheme, token, _ := strings.Cut(headers[0], " ")
			if !strings.EqualFold(scheme, "Bearer") || !validToken(token) {
				deny()
				return
			}
			digest := sha256.Sum256([]byte(token))
			p, err := lookup(r.Context(), digest)
			if errors.Is(err, ErrInvalid) {
				deny()
				return
			}
			if err != nil {
				shanraq.WriteError(w, r, err)
				return
			}
			if p.Subject == "" || !p.Expires.After(time.Now()) {
				deny()
				return
			}
			for _, permission := range required {
				if permission == "" || !slices.Contains(p.Permissions, permission) {
					shanraq.WriteError(w, r, &shanraq.Problem{Status: 403, Code: "forbidden"})
					return
				}
			}
			ctx := context.WithValue(r.Context(), subjectKey{}, p.Subject)
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, bearerKey{}, digest)))
		})
	}
}

func validToken(token string) bool {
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
	if !validToken(token) {
		return ErrInvalid
	}
	digest := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM shanraq.tokens WHERE digest=$1", digest[:])
	return err
}
