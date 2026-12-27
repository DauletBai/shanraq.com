package auth

import (
	"bufio"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"mime"
	"net"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Only the configured key set is authoritative. No redirects, discovery,
// embedded token keys or user-info calls.
func (o *openID) verifyToken(ctx context.Context, raw []byte, nonce string) (string, error) {
	var token struct {
		ID     string `json:"id_token"`
		Access string `json:"access_token"`
		Type   string `json:"token_type"`
		Error  any    `json:"error"`
	}
	if json.Unmarshal(raw, &token) != nil || token.Error != nil || token.Access == "" || !strings.EqualFold(token.Type, "Bearer") {
		return "", ErrInvalid
	}
	parts := strings.SplitN(token.ID, ".", 4)
	if len(parts) != 3 || strings.ContainsAny(token.ID, "\r\n") {
		return "", ErrInvalid
	}
	enc := base64.RawURLEncoding.Strict()
	var h struct {
		Algorithm string `json:"alg"`
		Key       string `json:"kid"`
		Type      string `json:"typ"`
	}
	header, err := enc.DecodeString(parts[0])
	if err != nil || json.Unmarshal(header, &h, json.RejectUnknownMembers(true)) != nil || h.Algorithm != "RS256" || (h.Type != "" && h.Type != "JWT") || h.Key == "" || len(h.Key) > 512 {
		return "", ErrInvalid
	}
	key := o.keys[h.Key]
	if o.remote != nil {
		key = o.remote.lookup(ctx, o, h.Key)
	}
	if key == nil {
		return "", ErrInvalid
	}
	sig, err := enc.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) != nil {
		return "", ErrInvalid
	}
	var c struct {
		Issuer    string  `json:"iss"`
		Subject   string  `json:"sub"`
		Nonce     string  `json:"nonce"`
		Audience  any     `json:"aud"`
		Party     *string `json:"azp"`
		Hash      *string `json:"at_hash"`
		Issued    int64   `json:"iat"`
		Expires   int64   `json:"exp"`
		NotBefore int64   `json:"nbf"`
	}
	payload, err := enc.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &c) != nil {
		return "", ErrInvalid
	}
	aud := c.Audience
	if a, ok := aud.([]any); ok && len(a) == 1 {
		aud = a[0]
	}
	now := o.now().Unix()
	if c.Issuer != o.config.Issuer || nonce == "" || c.Nonce != nonce || aud != o.config.ClientID ||
		(c.Party != nil && *c.Party != o.config.ClientID) || c.Issued < now-300 || c.Issued > now+30 || c.Expires <= now || c.Expires <= c.Issued || c.NotBefore > now || !ValidOpenIDSubject(c.Subject) {
		return "", ErrInvalid
	}
	if c.Hash != nil {
		sum := sha256.Sum256([]byte(token.Access))
		if *c.Hash != enc.EncodeToString(sum[:16]) {
			return "", ErrInvalid
		}
	}
	name := o.config.Users[c.Subject]
	if o.config.ResolveSubject != nil {
		name, err = o.config.ResolveSubject(ctx, c.Subject)
	}
	if err != nil || canonical(name) != name || !usernamePattern.MatchString(name) {
		return "", ErrInvalid
	}
	return name, nil
}

// Confidential client, client_secret_post. One bounded HTTP/1.1 exchange
// over verified TLS. Do not log request, response, or provider error bodies.
func exchangeCode(ctx context.Context, c OpenIDConfig, code, verifier string) ([]byte, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "redirect_uri": {c.RedirectURI}}.Encode()
	return providerRequest(ctx, c.TokenEndpoint, form)
}

func providerRequest(ctx context.Context, endpoint, form string) ([]byte, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, ErrInvalid
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if form == "" {
		_, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nAccept: application/json, application/jwk-set+json\r\n\r\n", u.RequestURI(), u.Host)
	} else {
		_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nAccept: application/json\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n\r\n%s", u.RequestURI(), u.Host, len(form), form)
	}
	if err != nil {
		return nil, err
	}
	return providerResponse(conn, form == "")
}

func providerResponse(r io.Reader, keys bool) ([]byte, error) {
	const limit = 64 << 10
	b := bufio.NewReader(io.LimitReader(r, 96<<10))
	p := textproto.NewReader(b)
	status, err := p.ReadLine()
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 200 ") {
		return nil, ErrInvalid
	}
	h, err := p.ReadMIMEHeader()
	if err != nil || len(h.Values("Content-Type")) != 1 || len(h.Values("Content-Encoding")) != 0 {
		return nil, ErrInvalid
	}
	typ, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || (typ != "application/json" && !(keys && typ == "application/jwk-set+json")) {
		return nil, ErrInvalid
	}
	if len(h.Values("Transfer-Encoding")) == 0 {
		n, err := strconv.ParseUint(h.Get("Content-Length"), 10, 32)
		if err != nil || n == 0 || n > limit || len(h.Values("Content-Length")) != 1 {
			return nil, ErrInvalid
		}
		body := make([]byte, n)
		_, err = io.ReadFull(b, body)
		return body, err
	}
	if len(h.Values("Content-Length")) != 0 || len(h.Values("Transfer-Encoding")) != 1 || !strings.EqualFold(h.Get("Transfer-Encoding"), "chunked") {
		return nil, ErrInvalid
	}
	var body []byte
	for {
		line, err := p.ReadLine()
		if err != nil {
			return nil, ErrInvalid
		}
		n, err := strconv.ParseUint(line, 16, 32)
		if err != nil || n > uint64(limit-len(body)) {
			return nil, ErrInvalid
		}
		if n == 0 {
			if line, err = p.ReadLine(); err != nil || line != "" {
				return nil, ErrInvalid
			}
			return body, nil
		}
		start := len(body)
		body = append(body, make([]byte, n)...)
		if _, err = io.ReadFull(b, body[start:]); err != nil {
			return nil, err
		}
		if line, err = p.ReadLine(); err != nil || line != "" {
			return nil, ErrInvalid
		}
	}
}
