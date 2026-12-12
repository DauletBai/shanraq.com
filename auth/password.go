// Package auth provides user accounts, browser sessions, role and permission checks, and bearer tokens.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
)

const passwordPrefix = "pbkdf2-sha256$600000$"

// HashPassword returns a versioned hash with a fresh 128-bit salt.
func HashPassword(password string) (string, error) {
	if password == "" || len(password) > 4096 {
		return "", errors.New("auth: invalid password length")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return passwordPrefix + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key), nil
}

// VerifyPassword accepts only the supported algorithm and work factor.
func VerifyPassword(encoded, password string) bool {
	if password == "" || len(password) > 4096 || len(encoded) != len(passwordPrefix)+22+1+43 {
		return false
	}
	body, ok := strings.CutPrefix(encoded, passwordPrefix)
	if !ok {
		return false
	}
	s, k, ok := strings.Cut(body, "$")
	if !ok {
		return false
	}
	enc := base64.RawStdEncoding.Strict()
	salt, e1 := enc.DecodeString(s)
	want, e2 := enc.DecodeString(k)
	if e1 != nil || e2 != nil || len(salt) != 16 || len(want) != 32 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
