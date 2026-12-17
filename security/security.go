// Package security provides HTTP protections for same-origin applications.
package security

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"shanraq.com/internal/webpolicy"
)

// Policy adds optional host restrictions and direct TLS policy to Protect.
// The zero value is suitable for same-origin applications on localhost.
type Policy struct {
	// AllowedHosts matches r.Host, including any port, case-insensitively.
	// An empty list leaves host validation to the deployment.
	AllowedHosts []string
	// HSTSMaxAge enables Strict-Transport-Security on direct TLS connections.
	// Use whole seconds. Zero leaves HSTS to the HTTPS terminator.
	HSTSMaxAge time.Duration
}

// Protect applies the default browser headers and cross-origin request checks.
func Protect(next http.Handler) http.Handler {
	return Policy{}.Wrap(next)
}

// Wrap constructs the middleware once at startup. Invalid configuration panics.
// This middleware neither authenticates callers nor grants cross-origin access.
func (p Policy) Wrap(next http.Handler) http.Handler {
	if next == nil {
		panic("security: nil handler")
	}
	if p.HSTSMaxAge < 0 || p.HSTSMaxAge%time.Second != 0 {
		panic("security: expected a nonnegative whole-second HSTS age")
	}
	hosts := slices.Clone(p.AllowedHosts)
	for _, host := range hosts {
		if host == "" || strings.ContainsAny(host, " \t\r\n/\\?#@*,") {
			panic("security: expected a literal host with an optional port")
		}
	}
	hsts := "max-age=" + strconv.FormatInt(int64(p.HSTSMaxAge/time.Second), 10)
	return webpolicy.Handler(func(w http.ResponseWriter, r *http.Request, fields *webpolicy.Fields) http.Handler {
		if fields != nil {
			fields.Apply(w.Header())
		}
		if len(hosts) > 0 && !slices.ContainsFunc(hosts, func(host string) bool { return strings.EqualFold(host, r.Host) }) {
			reject(w, http.StatusMisdirectedRequest, `{"error":"invalid_host"}`)
			return nil
		}
		if p.HSTSMaxAge > 0 && r.TLS != nil {
			if h := w.Header(); h.Get("Strict-Transport-Security") == "" {
				h.Set("Strict-Transport-Security", hsts)
			}
		}
		if !webpolicy.Allowed(r) {
			reject(w, http.StatusForbidden, `{"error":"forbidden"}`)
			return nil
		}
		return next
	})
}

func reject(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
