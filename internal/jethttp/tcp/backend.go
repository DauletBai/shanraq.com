package tcp

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"shanraq.com/internal/jethttp"
)

// Options applies only to the public backend adapter. Keep the original
// research constructors independent of this wider HTTP profile.
type Options struct {
	Host           string
	Authenticate   func(context.Context, string) (string, bool)
	ResolveBearer  func(context.Context, string) (Claims, error)
	AllowAnonymous bool
	BrowserReads   bool
	Polling        bool
	BatchReads     bool
	MaxConnections int
	MaxInFlight    int
	MaxRequests    int
	HeaderTimeout  time.Duration
	IdleTimeout    time.Duration
	BodyTimeout    time.Duration
	WriteTimeout   time.Duration
	RequestTimeout time.Duration
}

func NewBackend(o Options, endpoints []Endpoint, middleware ...Middleware) (*Server, error) {
	policies := 0
	for _, enabled := range [...]bool{o.AllowAnonymous, o.Authenticate != nil, o.ResolveBearer != nil} {
		if enabled {
			policies++
		}
	}
	if policies != 1 {
		return nil, errors.New("jethttp: configure exactly one of Authenticate, ResolveBearer or AllowAnonymous")
	}
	parser, valid := jethttp.NewHeaderParser(o.Host)
	if !valid {
		return nil, errors.New("jethttp: invalid host or port")
	}
	if o.MaxConnections == 0 {
		o.MaxConnections = 512
	}
	if o.MaxInFlight == 0 {
		o.MaxInFlight = o.MaxConnections
	}
	if o.MaxConnections < 1 || o.MaxInFlight < 1 || o.MaxInFlight > o.MaxConnections || o.MaxRequests < 0 {
		return nil, errors.New("jethttp: invalid connection or request limit")
	}
	for field, def := range map[*time.Duration]time.Duration{
		&o.HeaderTimeout: 5 * time.Second, &o.IdleTimeout: 15 * time.Second,
		&o.BodyTimeout: 5 * time.Second, &o.WriteTimeout: 5 * time.Second, &o.RequestTimeout: 4 * time.Second,
	} {
		if *field < 0 {
			return nil, errors.New("jethttp: negative timeout")
		}
		if *field == 0 {
			*field = def
		}
	}
	s, err := buildAPI(WithRequest, o.Host, o.RequestTimeout, endpoints, middleware)
	if err != nil {
		return nil, err
	}
	s.options = &o
	s.parser = parser
	if o.MaxInFlight < o.MaxConnections {
		s.slots = make(chan struct{}, o.MaxInFlight)
	}
	return s, nil
}

// Only the Authorization header can supply credentials. Reject ambiguous
// query strings and bound the number of decoded key/value pairs.
func parseQuery(raw []byte) (url.Values, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	q := string(raw)
	if strings.Count(q, "&") >= 32 {
		return nil, false
	}
	v, err := url.ParseQuery(q)
	if err != nil {
		return nil, false
	}
	for k, values := range v {
		if k == "" || strings.EqualFold(k, "access_token") || !validText(k) {
			return nil, false
		}
		for _, x := range values {
			if !validText(x) {
				return nil, false
			}
		}
	}
	return v, true
}

func validText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if c < 32 || c == 127 {
			return false
		}
	}
	return true
}

func bearer(value []byte) (string, bool) {
	if len(value) < 8 || !strings.EqualFold(string(value[:7]), "Bearer ") {
		return "", false
	}
	data := strings.TrimLeft(string(value[7:]), " ")
	token := strings.TrimRight(data, "=")
	if token == "" {
		return "", false
	}
	for i := range len(token) {
		c := token[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~+/", c) >= 0) {
			return "", false
		}
	}
	return data, true
}
