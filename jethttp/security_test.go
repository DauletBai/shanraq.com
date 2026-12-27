package jethttp_test

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"shanraq.com/jethttp"
)

// A connection can carry requests for different users. A previous grant
// must never survive a user change, revocation or failed identity lookup.
func TestRequestScopedGrants(t *testing.T) {
	for _, mode := range []struct {
		name        string
		poll, batch bool
	}{{"standard", false, false}, {"polling", true, false}, {"grouped", true, true}} {
		t.Run(mode.name, func(t *testing.T) {
			editor := jethttp.Claims{Subject: "editor", Roles: []string{"staff"}, Permissions: []string{"books.write"}}
			var calls atomic.Int32
			cfg := jethttp.Config{Polling: mode.poll, BatchReads: mode.batch, ResolveBearer: func(_ context.Context, token string) (jethttp.Claims, error) {
				switch token {
				case "staff":
					return editor, nil
				case "guest":
					return jethttp.Claims{Subject: "guest"}, nil
				case "offline":
					return editor, errors.New("private directory error")
				case "blank":
					return jethttp.Claims{Subject: " \t", Permissions: editor.Permissions}, nil
				default:
					return jethttp.Claims{}, nil
				}
			}}
			_, addr, _ := start(t, cfg, func(ctx context.Context, in jethttp.Input) jethttp.Reply {
				calls.Add(1)
				grants, ok := jethttp.CurrentClaims(ctx)
				if !ok || grants.Subject != in.Subject || jethttp.Permitted(ctx, "other", "books.write") {
					t.Error("claims not bound to request subject")
				}
				if in.Subject == "editor" {
					if strings.Join(grants.Roles, ",") != "staff" || strings.Join(grants.Permissions, ",") != "books.write" {
						t.Error("missing original grants")
					} else {
						grants.Roles[0] = "changed"
						grants.Permissions[0] = "changed"
					}
				} else if len(grants.Roles)+len(grants.Permissions) != 0 {
					t.Error("previous request's grants survived")
				}
				if !jethttp.Permitted(ctx, in.Subject, "books.write") {
					return jethttp.JSON(403, "denied")
				}
				return jethttp.JSON(200, in.Subject)
			})
			conn := dial(t, addr)
			reader := bufio.NewReader(conn)
			steps := []struct {
				token  string
				status int
				body   string
			}{
				{"staff", 200, `"editor"`},
				{"guest", 403, `"denied"`},
				{"revoked", 401, `{"error":"unauthorized"}`},
				{"blank", 401, `{"error":"unauthorized"}`},
				{"staff", 200, `"editor"`},
				{"offline", 503, `{"error":"unavailable"}`},
			}
			var requests strings.Builder
			for _, s := range steps {
				requests.WriteString(get[:len(get)-2] + "Authorization: Bearer " + s.token + "\r\n\r\n")
			}
			write(t, conn, requests.String())
			for _, s := range steps {
				resp, body := read(t, reader, "GET", s.status)
				if resp.Close != (s.status == 503) || (resp.Header.Get("WWW-Authenticate") == "Bearer") != (s.status == 401) {
					t.Errorf("unexpected response headers for status %d", s.status)
				}
				if body != s.body {
					t.Errorf("status %d: unexpected body %q", s.status, body)
				}
			}
			if calls.Load() != 3 {
				t.Errorf("action called %d times", calls.Load())
			}
		})
	}
}
