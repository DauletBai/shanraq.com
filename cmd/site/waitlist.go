package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	template "shanraq.com/jettmpl/layout"
	"slices"
	"strings"
	"sync"
	"time"

	"shanraq.com/jethttp/web"
	"shanraq.com/ratelimit"
	"shanraq.com/validation"
)

const waitPath = "/studio/waitlist"
const lifetime = 90 * 24 * time.Hour

type signup struct {
	Email       string
	Use         string
	Platform    string
	Joined      time.Time
	ReceiptHash string
}

// The public site runs as one process. All changes replace a bounded private
// snapshot so a failed write cannot truncate existing registrations.
type waitlist struct {
	mu         sync.Mutex
	path       string
	entries    []signup
	limiter    *ratelimit.Limiter
	production bool
}

func openWaitlist(ctx context.Context, dir string, production bool) (*waitlist, error) {
	l := &waitlist{production: production, limiter: ratelimit.NewMemory(4096)}
	if dir == "" {
		return l, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(dir) || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("STUDIO_WAITLIST_DIR must be an absolute private directory (0700)")
	}
	l.path = filepath.Join(dir, "registrations.json")
	b, err := os.ReadFile(l.path)
	if err == nil {
		if json.Unmarshal(b, &l.entries) != nil || l.entries == nil {
			return nil, errors.New("invalid waitlist snapshot")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err = l.update(time.Now(), nil, ""); err != nil {
		return nil, err
	}
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if l.update(now, nil, "") != nil {
					slog.Error("waitlist retention failed")
				}
			}
		}
	}()
	return l, nil
}

func (l *waitlist) update(now time.Time, add *signup, remove string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := make([]signup, 0, len(l.entries)+1)
	for _, e := range l.entries {
		if !e.Joined.Add(lifetime).After(now) || (remove != "" && e.ReceiptHash == remove) {
			continue
		}
		if add != nil && strings.EqualFold(e.Email, add.Email) {
			add = nil
		}
		next = append(next, e)
	}
	if add == nil && len(next) == len(l.entries) {
		return nil
	}
	if add != nil {
		if len(next) >= 5000 {
			return errors.New("waitlist full")
		}
		next = append(next, *add)
	}
	f, err := os.CreateTemp(filepath.Dir(l.path), ".signup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), l.path); err != nil {
		return err
	}
	l.entries = next
	return nil
}

func receiptHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func siteClient(r *web.Request, production bool) string {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	ip := addr.Addr()
	// Production listens on loopback behind Caddy. Only trust its last hop.
	if production && ip.IsLoopback() {
		forwarded := r.Header.Get("X-Forwarded-For")
		if peer, err := netip.ParseAddr(strings.TrimSpace(forwarded[strings.LastIndexByte(forwarded, ',')+1:])); err == nil {
			ip = peer
		}
	}
	return ip.Unmap().String()
}

type waitPage struct {
	Section, Title, State, Message string
}

func (l *waitlist) handler(pages *template.Template) web.Handler {
	return func(w *web.Response, r *web.Request) {
		// Keep the Origin on same-site form submissions without leaking external referrers.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "private, no-store")
		render := func(code int, state, msg string) {
			web.Render(w, code, pages, "layout", waitPage{"waitlist", "Studio Desktop waitlist · Shan'raq", state, msg})
		}
		cookieName := "studio-interest"
		if l.production {
			cookieName = "__Host-studio-interest"
		}
		c, err := getCookie(r, cookieName)
		token := ""
		if err == nil && len(c.Value) >= 26 && len(c.Value) <= 64 {
			token = c.Value
		}
		if l.path == "" {
			render(200, "disabled", "")
			return
		}
		if r.Method != "POST" {
			state := "join"
			if token != "" {
				state = "joined"
			}
			render(200, state, "")
			return
		}
		origin := "http://" + r.Host
		if l.production {
			origin = "https://shanraq.com"
		}
		if r.Header.Get("Origin") != origin || len(r.Header.Values("Origin")) != 1 {
			web.Error(w, "Invalid origin", 403)
			return
		}
		decision, err := l.limiter.Allow(r.Context(), ratelimit.Policy{Name: "studio", Every: time.Minute, Burst: 6}, siteClient(r, l.production))
		if err != nil || !decision.Allowed {
			w.Header().Set("Retry-After", "60")
			render(429, "error", "Too many requests. Try again in a minute.")
			return
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		form, parseErr := url.ParseQuery(string(r.Body))
		if len(r.Body) > 2048 || media != "application/x-www-form-urlencoded" || parseErr != nil {
			render(400, "error", "Check the form and try again.")
			return
		}

		now := time.Now().UTC()
		age := int(lifetime.Seconds())
		switch form.Get("action") {
		case "join":
			if token != "" {
				web.Redirect(w, waitPath, 303)
				return
			}
			email := strings.TrimSpace(form.Get("email"))
			use, platform := form.Get("use"), form.Get("platform")
			_, domain, _ := strings.Cut(email, "@")
			if len(email) > 254 || validation.Email(email) != "" || !strings.Contains(domain, ".") ||
				form.Get("consent") != "yes" || !slices.Contains([]string{"", "personal", "client", "team"}, use) ||
				!slices.Contains([]string{"", "macOS", "Windows", "Linux"}, platform) {
				render(422, "join", "Enter a valid email address and confirm that you want a launch email.")
				return
			}
			token = rand.Text()
			err = l.update(now, &signup{email, use, platform, now, receiptHash(token)}, "")
		case "withdraw":
			if token != "" {
				err = l.update(now, nil, receiptHash(token))
			}
			age = -1
			token = ""
		default:
			web.Error(w, "Invalid action", 400)
			return
		}
		if err != nil {
			slog.Error("waitlist write failed")
			render(503, "error", "We could not save your change. Please try again later.")
			return
		}
		setCookie(w, &cookie{Name: cookieName, Value: token, MaxAge: age, Path: "/", Secure: l.production, HttpOnly: true, SameSite: "Lax"})
		web.Redirect(w, waitPath, 303)
	}
}
