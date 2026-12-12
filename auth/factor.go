package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"time"

	"shanraq.com"
)

func securityCipher(key []byte) (cipher.AEAD, error) {
	if key == nil {
		return nil, nil
	}
	if len(key) != 32 || hmac.Equal(key, make([]byte, 32)) {
		return nil, errors.New("auth: provide 32 random key bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Sessions) seal(purpose string, data []byte) string {
	return base64.RawURLEncoding.EncodeToString(s.cipher.Seal(nil, nil, data, []byte(purpose)))
}

func (s *Sessions) open(purpose, token string) ([]byte, error) {
	if s.cipher == nil || len(token) > 4096 {
		return nil, ErrInvalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return nil, ErrInvalid
	}
	plain, err := s.cipher.Open(nil, nil, b, []byte(purpose))
	if err != nil {
		return nil, ErrInvalid
	}
	return plain, nil
}

// Tickets expire on any account revision change. Enrollment tickets are also
// tied to the browser session that initiated the change.
type ticket struct {
	Username string
	Revision int64
	Expires  int64
	Binding  [32]byte
	Value    string
}

func (s *Sessions) issue(a account, purpose, value string, key [32]byte, ttl time.Duration) (string, error) {
	data, err := json.Marshal(ticket{a.Username, a.Revision, s.now().Add(ttl).Unix(), key, value})
	if err != nil {
		return "", err
	}
	return s.seal(purpose, data), nil
}

func (s *Sessions) readTicket(token, purpose string, a account, key [32]byte) (string, error) {
	raw, err := s.open(purpose, token)
	var t ticket
	if err != nil || json.Unmarshal(raw, &t) != nil || t.Username != a.Username || t.Revision != a.Revision || t.Binding != key || s.now().Unix() >= t.Expires || a.Disabled {
		return "", ErrInvalid
	}
	return t.Value, nil
}

// RFC 6238 with the six-digit SHA-1 profile supported by authenticator apps.
func totp(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	n := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

func matchStep(secret []byte, code string, now time.Time) (int64, error) {
	step := now.Unix() / 30
	for _, n := range []int64{step, step - 1, step + 1} {
		if hmac.Equal([]byte(code), []byte(totp(secret, n))) {
			return n, nil
		}
	}
	return 0, ErrInvalid
}

func (s *Sessions) verifyFactor(ctx context.Context, a account, code string) error {
	if a.Factor == "" {
		return nil
	}
	secret, err := s.open("totp:"+a.Username, a.Factor)
	if err != nil {
		return err
	}
	step, err := matchStep(secret, code, s.now())
	if err != nil {
		return err
	}
	return s.store.consume(ctx, a, step)
}

func (s *Sessions) reauth(r *http.Request, password, code string) (account, error) {
	name, _ := Subject(r.Context())
	if !s.attempts.begin(name, s.now()) {
		return account{}, &shanraq.Problem{Status: 429, Code: "too_many_attempts"}
	}
	defer s.attempts.end()
	a, err := s.currentAccount(r)
	if err != nil {
		return account{}, err
	}
	if !VerifyPassword(a.Hash, password) {
		return account{}, ErrInvalid
	}
	return a, s.verifyFactor(r.Context(), a, code)
}

func sendJSON[T any](w http.ResponseWriter, r *http.Request, value T) {
	shanraq.JSON(200, func(*http.Request) (T, error) { return value, nil }).ServeHTTP(w, r)
}

func (s *Sessions) beginMFA(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Password string `json:"password"`
	}](r, 32<<10)
	if err != nil {
		authError(w, r, err)
		return
	}
	a, err := s.reauth(r, in.Password, "")
	if err != nil {
		authError(w, r, err)
		return
	}
	if a.Factor != "" {
		reject(w, r, 409, "already_enabled")
		return
	}
	secret := make([]byte, 20)
	rand.Read(secret)
	value := base32.StdEncoding.EncodeToString(secret)
	key, _ := cookieDigest(r)
	token, err := s.issue(a, "enroll", value, key, 5*time.Minute)
	if err != nil {
		authError(w, r, err)
		return
	}
	sendJSON(w, r, map[string]string{"secret": value, "ticket": token})
}

func (s *Sessions) confirmMFA(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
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
	value, err := s.readTicket(in.Ticket, "enroll", a, key)
	if err != nil || a.Factor != "" {
		authError(w, r, ErrInvalid)
		return
	}
	if !s.attempts.begin(a.Username, s.now()) {
		reject(w, r, 429, "too_many_attempts")
		return
	}
	defer s.attempts.end()
	secret, err := base32.StdEncoding.DecodeString(value)
	if err != nil {
		authError(w, r, ErrInvalid)
		return
	}
	a.Step, err = matchStep(secret, in.Code, s.now())
	if err != nil {
		authError(w, r, err)
		return
	}
	rescue := rand.Text()
	a.RescueHash = digestText(rescue)
	a.Factor = s.seal("totp:"+a.Username, secret)
	if err = s.update(r.Context(), a, "mfa_enabled"); err != nil {
		authError(w, r, err)
		return
	}
	writeCookie(w, "", time.Time{})
	sendJSON(w, r, map[string]string{"recovery_code": rescue})
}

func digestText(value string) string {
	digest := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func (s *Sessions) disableMFA(w http.ResponseWriter, r *http.Request) {
	in, err := shanraq.Decode[credentials](r, 32<<10)
	if err != nil {
		authError(w, r, err)
		return
	}
	a, err := s.reauth(r, in.Password, in.Code)
	if err != nil {
		authError(w, r, err)
		return
	}
	s.clearFactor(w, r, a, "mfa_disabled")
}

func (s *Sessions) recoverMFA(w http.ResponseWriter, r *http.Request) {
	in, ok := s.credentials(w, r)
	if !ok {
		return
	}
	defer s.attempts.end()
	a, err := s.store.load(r.Context(), in.Username)
	if errors.Is(err, ErrInvalid) {
		a.Hash = dummyHash
	} else if err != nil {
		authError(w, r, err)
		return
	}
	if !VerifyPassword(a.Hash, in.Password) || a.Disabled || !hmac.Equal([]byte(a.RescueHash), []byte(digestText(in.Code))) {
		s.record(r.Context(), a.Username, "recovery_failed")
		authError(w, r, ErrInvalid)
		return
	}
	s.clearFactor(w, r, a, "mfa_recovered")
}

func (s *Sessions) clearFactor(w http.ResponseWriter, r *http.Request, a account, action string) {
	if a.Factor == "" {
		authError(w, r, ErrInvalid)
		return
	}
	a.Factor, a.RescueHash, a.Step = "", "", 0
	if err := s.update(r.Context(), a, action); err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, "", time.Time{})
}
