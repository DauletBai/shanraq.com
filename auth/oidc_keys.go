package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json/v2"
	"math/big"
	"strings"
	"sync"
	"time"
)

// One cache per issuer configuration. Do not queue requests behind network
// I/O if their key is still valid. Never keep expired keys after an outage.
type providerKeys struct {
	mu             sync.Mutex
	current        map[string]*rsa.PublicKey
	expires, retry time.Time
	loading        chan struct{}
	fetch          func(context.Context, string, string) ([]byte, error)
}

func (p *providerKeys) lookup(ctx context.Context, o *openID, kid string) *rsa.PublicKey {
	for {
		p.mu.Lock()
		now := o.now()
		if key := p.current[kid]; key != nil && now.Before(p.expires) {
			p.mu.Unlock()
			return key
		}
		if wait := p.loading; wait != nil {
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil
			case <-wait:
				continue
			}
		}
		if now.Before(p.retry) || ctx.Err() != nil {
			p.mu.Unlock()
			return nil
		}
		p.loading = make(chan struct{})
		p.mu.Unlock()

		data, err := p.fetch(ctx, o.config.JWKSURI, "")
		var next map[string]*rsa.PublicKey
		if err == nil {
			next = parseSigningKeys(data)
		}
		p.mu.Lock()
		now = o.now()
		if next != nil {
			p.current = next
			p.expires = now.Add(5 * time.Minute)
		}
		p.retry = now.Add(30 * time.Second)
		close(p.loading)
		p.loading = nil
		p.mu.Unlock()
		return next[kid]
	}
}

func parseSigningKeys(raw []byte) map[string]*rsa.PublicKey {
	var set struct {
		Keys []struct {
			ID         string   `json:"kid"`
			Type       string   `json:"kty"`
			Use        string   `json:"use"`
			Algorithm  string   `json:"alg"`
			Operations []string `json:"key_ops"`
			N          string   `json:"n"`
			E          string   `json:"e"`
			Private    string   `json:"d"`
		} `json:"keys"`
	}
	if len(raw) > 64<<10 || json.Unmarshal(raw, &set) != nil || len(set.Keys) > 64 {
		return nil
	}
	keys := make(map[string]*rsa.PublicKey)
	seen := make(map[string]bool)
	for _, k := range set.Keys {
		if k.Private != "" || len(k.ID) > 512 || seen[k.ID] {
			return nil
		}
		if k.ID == "" {
			continue
		}
		seen[k.ID] = true
		if k.Type != "RSA" || (k.Use != "" && k.Use != "sig") || (k.Algorithm != "" && k.Algorithm != "RS256") {
			continue
		}
		if k.Operations != nil && (len(k.Operations) != 1 || k.Operations[0] != "verify") {
			continue
		}
		if len(k.N) > 1366 || len(k.E) > 6 || strings.ContainsAny(k.N+k.E, "\r\n") {
			return nil
		}
		enc := base64.RawURLEncoding.Strict()
		nb, err := enc.DecodeString(k.N)
		eb, ee := enc.DecodeString(k.E)
		if err != nil || ee != nil || len(nb) == 0 || len(eb) == 0 || nb[0] == 0 || eb[0] == 0 {
			return nil
		}
		n := new(big.Int).SetBytes(nb)
		e := new(big.Int).SetBytes(eb).Int64()
		if n.BitLen() < 2048 || n.BitLen() > 8192 || n.Bit(0) == 0 || e < 3 || e > 2147483647 || e%2 == 0 {
			return nil
		}
		keys[k.ID] = &rsa.PublicKey{N: n, E: int(e)}
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}
