package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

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

func siteClient(r *http.Request, production bool) string {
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

func (l *waitlist) handler(pages *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Keep the Origin on same-site form submissions without leaking external referrers.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "private, no-store")
		render := func(code int, state, msg string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			if err := pages.ExecuteTemplate(w, "layout", waitPage{"waitlist", "Early access · Shanraq Studio", state, msg}); err != nil {
				slog.Error("waitlist template failed", "error", err)
			}
		}
		cookieName := "studio-interest"
		if l.production {
			cookieName = "__Host-studio-interest"
		}
		c, err := r.Cookie(cookieName)
		token := ""
		if err == nil && len(c.Value) >= 26 && len(c.Value) <= 64 {
			token = c.Value
		}
		if l.path == "" {
			render(200, "disabled", "")
			return
		}
		if r.Method != http.MethodPost {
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
			http.Error(w, "Invalid origin", 403)
			return
		}
		decision, err := l.limiter.Allow(r.Context(), ratelimit.Policy{Name: "studio", Every: time.Minute, Burst: 6}, siteClient(r, l.production))
		if err != nil || !decision.Allowed {
			w.Header().Set("Retry-After", "60")
			render(429, "error", "Too many requests. Try again in a minute.")
			return
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		if media != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
			render(400, "error", "Check the form and try again.")
			return
		}
		form := r.PostForm
		now := time.Now().UTC()
		age := int(lifetime.Seconds())
		switch form.Get("action") {
		case "join":
			if token != "" {
				http.Redirect(w, r, waitPath, http.StatusSeeOther)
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
			http.Error(w, "Invalid action", 400)
			return
		}
		if err != nil {
			slog.Error("waitlist write failed")
			render(503, "error", "We could not save your change. Please try again later.")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, MaxAge: age, Path: "/", Secure: l.production, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, waitPath, http.StatusSeeOther)
	}
}
