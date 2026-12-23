package main

import (
	"errors"
	"strconv"
	"strings"

	"shanraq.com/jethttp/web"
)

type cookie struct {
	Name, Value, Path, SameSite string
	MaxAge                      int
	HttpOnly, Secure            bool
}

func getCookie(r *web.Request, name string) (*cookie, error) {
	for field := range strings.SplitSeq(r.Header.Get("Cookie"), ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(field), "=")
		if ok && k == name {
			return &cookie{Name: k, Value: v}, nil
		}
	}
	return nil, errors.New("missing cookie")
}
func setCookie(w *web.Response, c *cookie) {
	s := c.Name + "=" + c.Value + "; Path=/; Max-Age=" + strconv.Itoa(max(c.MaxAge, 0)) + "; HttpOnly; SameSite=Lax"
	if c.Secure {
		s += "; Secure"
	}
	w.Header().Add("Set-Cookie", s)
}
