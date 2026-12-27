package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
)

// Suite serves related models with one account directory and one role per
// member. Owners may narrow role permissions per member. Use a dedicated database.
type Suite struct {
	name, scope string
	panels      []*Panel
}

var suiteName = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

// NewSuite snapshots a closed set of panels. Changing the set or project name
// requires explicit reprovisioning so old roles cannot gain new grants.
func NewSuite(name string, panels ...*Panel) (*Suite, error) {
	if !suiteName.MatchString(name) || len(panels) == 0 || len(panels) > 12 {
		return nil, errors.New("admin: invalid suite")
	}
	s := &Suite{name: name}
	var names []string
	for _, p := range panels {
		if p == nil || p.db == nil || !identifier.MatchString(p.name) || slices.Contains(names, p.name) {
			return nil, errors.New("admin: expected distinct valid panels")
		}
		if p.db != panels[0].db || p.workspace != panels[0].workspace || !bytes.Equal(p.key, panels[0].key) {
			return nil, errors.New("admin: expected distinct panels sharing one database, workspace and security key")
		}
		if len(p.tasks) > 0 {
			return nil, errors.New("admin: background workers require a dedicated panel")
		}
		names = append(names, p.name)
		copyPanel := *p
		copyPanel.suite = s
		s.panels = append(s.panels, &copyPanel)
	}
	for _, p := range s.panels {
		for _, fields := range [][]Field{p.fields, p.links} {
			for _, f := range fields {
				if f.Target != "" && !slices.Contains(names, f.Target) {
					return nil, fmt.Errorf("admin: missing related model %s", f.Target)
				}
			}
		}
	}
	slices.Sort(names)
	digest := sha256.Sum256([]byte(name + ":" + strings.Join(names, ",")))
	s.scope = fmt.Sprintf("suite-%x", digest[:16])
	return s, nil
}

func (p *Panel) scope() string {
	if p.suite != nil {
		return p.suite.scope
	}
	return p.name
}

func (p *Panel) metadata() any {
	if p.suite == nil {
		return nil
	}
	var names []string
	refs := []map[string]string{}
	for _, other := range p.suite.panels {
		names = append(names, other.name)
		for _, f := range other.fields {
			if f.Target == p.name {
				refs = append(refs, map[string]string{"model": other.name, "field": f.Name})
			}
		}
	}
	return map[string]any{"name": p.suite.name, "models": names, "incoming": refs}
}

// Bootstrap installs every workflow and creates one owner atomically.
func (s *Suite) Bootstrap(ctx context.Context, user, password string) error {
	if len(s.panels) == 0 {
		return errors.New("admin: empty suite")
	}
	return s.panels[0].bootstrap(ctx, user, password, s.panels)
}

// ServeWorkspace verifies every panel before serving any requests.
func (s *Suite) ServeWorkspace(ctx context.Context) (web.Handler, error) {
	if len(s.panels) == 0 {
		return nil, errors.New("admin: empty suite")
	}
	var installed bool
	if err := s.panels[0].db.QueryRowContext(ctx, "SELECT to_regclass('shanraq_admin.staff') IS NOT NULL").Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return nil, errors.New("admin: run Suite.InstallAccess before serving this workspace")
	}
	handlers := map[string]web.Handler{}
	for _, p := range s.panels {
		h, err := p.ServeWorkspace(ctx)
		if err != nil {
			return nil, err
		}
		handlers[p.name] = h
	}
	return selectPanel(handlers, s.panels[0].name), nil
}

// ServeWithOpenID enables corporate sign-in for this workspace only.
// The callback must match the canonical hostname of the verified database.
func (s *Suite) ServeWithOpenID(ctx context.Context, c auth.OpenIDConfig) (web.Handler, error) {
	h, err := s.ServeWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	p := s.panels[0]
	if !p.matchesCallback(c.RedirectURI) {
		return nil, errors.New("admin: OpenID redirect URI must match the workspace")
	}
	sessions, err := p.sessions(p.db, "")
	if err != nil {
		return nil, err
	}
	return sessions.WithOpenID(c, h)
}

func (p *Panel) matchesCallback(uri string) bool {
	host := "localhost:18444"
	if p.workspace != "" {
		host = p.workspace + "." + host
	}
	return uri == "https://"+host+"/auth/oidc/callback"
}

func selectPanel(handlers map[string]web.Handler, first string) web.Handler {
	return func(w *web.Response, r *web.Request) {
		values := r.Header.Values("X-Shanraq-Model")
		var h web.Handler
		if len(values) == 1 {
			h = handlers[values[0]]
		}
		if len(values) == 0 {
			switch r.URL.Path {
			case "/", "/admin.css", "/admin.js", "/panel.js", "/mark.svg", "/model":
				if r.Method == "GET" {
					h = handlers[first]
				}
			default:
				if strings.HasPrefix(r.URL.Path, "/auth/") {
					h = handlers[first]
				}
			}
		}
		if h == nil {
			w.Header().Set("Cache-Control", "no-store")
			web.Error(w, "Select one workspace model", 400)
			return
		}
		h(w, r)
	}
}

// A single PostgreSQL statement gives every count the same snapshot.
func (s *Suite) overview(w *web.Response, r *web.Request) {
	var queries []string
	var args []any
	for i, p := range s.panels {
		queries = append(queries, statsQuery(p.name, i+1))
		args = append(args, p.name)
	}
	rows, err := s.panels[0].db.QueryContext(r.Context(), strings.Join(queries, " UNION ALL "), args...)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	counts := map[string]map[string]int64{}
	for rows.Next() {
		var name string
		var total, created, updated, removed int64
		if err := rows.Scan(&name, &total, &created, &updated, &removed); err != nil {
			failure(w)
			return
		}
		counts[name] = map[string]int64{"total": total, "created": created, "updated": updated, "removed": removed}
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, counts)
}
