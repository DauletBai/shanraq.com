package auth

import (
	"context"
	"encoding/json/v2"
	"mime"
	"strings"

	"shanraq.com/jethttp"
	"shanraq.com/jethttp/web"
)

type subjectKey struct{}

// Subject reports the username verified by the session middleware.
func Subject(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(subjectKey{}).(string)
	if !ok {
		c, found := jethttp.CurrentClaims(ctx)
		return c.Subject, found
	}
	return id, ok
}

type sessionProblem struct {
	Status int
	Code   string
}

func (p *sessionProblem) Error() string { return p.Code }

func decode[T any](r *web.Request, limit int) (T, error) {
	var zero T
	types := r.Header.Values("Content-Type")
	if len(types) != 1 {
		return zero, &sessionProblem{415, "expected_json"}
	}
	kind, _, err := mime.ParseMediaType(types[0])
	if err != nil || kind != "application/json" {
		return zero, &sessionProblem{415, "expected_json"}
	}
	if len(r.Body) > limit {
		return zero, &sessionProblem{413, "body_too_large"}
	}
	var v *T
	if err := json.Unmarshal(r.Body, &v, json.RejectUnknownMembers(true)); err != nil || v == nil {
		return zero, &sessionProblem{400, "invalid_json"}
	}
	return *v, nil
}

// Browser writes must originate on the same HTTPS host. The listener
// validates Host before dispatch. Never trust forwarded headers here.
func sameSite(r *web.Request) bool {
	origin := r.Header.Values("Origin")
	site := r.Header.Values("Sec-Fetch-Site")
	return r.Host != "" && len(origin) == 1 && strings.EqualFold(origin[0], "https://"+r.Host) && (len(site) == 0 || len(site) == 1 && site[0] == "same-origin")
}
