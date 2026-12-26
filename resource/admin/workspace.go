package admin

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"shanraq.com/jethttp/web"
)

var slug = regexp.MustCompile("^[a-z][a-z0-9]{0,30}$")

// Workspace binds a panel to a dedicated tenant database and generated links.
// Configure it before bootstrap or serving. The empty name is single-company mode.
func (p *Panel) Workspace(name string, links []Field) error {
	if name != "" && !slug.MatchString(name) {
		return errors.New("invalid workspace name")
	}
	seen := map[string]bool{}
	for _, f := range p.fields {
		seen[f.Name] = true
	}
	for _, f := range links {
		if !identifier.MatchString(f.Name) || !identifier.MatchString(f.Target) || len(p.name)+1+len(f.Name) > 63 || seen[f.Name] || f.Kind != "many" {
			return errors.New("invalid workspace relation")
		}
		seen[f.Name] = true
	}
	p.links = cloneFields(links)
	p.workspace = name
	return nil
}

const workspaceDDL = `
CREATE TABLE IF NOT EXISTS shanraq_admin.workspace (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 name text NOT NULL
);
CREATE TABLE IF NOT EXISTS shanraq_admin.profiles (
 model text NOT NULL, name text NOT NULL, grants jsonb NOT NULL,
 PRIMARY KEY(model,name)
);`

func (p *Panel) verify(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	var name string
	if err := db.QueryRowContext(ctx, "SELECT name FROM shanraq_admin.workspace WHERE singleton").Scan(&name); err != nil || name != p.workspace {
		return errors.New("admin: database workspace mismatch or setup incomplete")
	}
	return nil
}

// Upgrade adds workspace metadata to an existing single-company panel.
func (p *Panel) Upgrade(ctx context.Context) error {
	if p.workspace != "" {
		return errors.New("upgrade requires single-company mode")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT 1 FROM shanraq_admin.accounts LIMIT 0"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, workspaceDDL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO shanraq_admin.workspace(name) VALUES ('') ON CONFLICT DO NOTHING"); err != nil {
		return err
	}
	if err = p.verify(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ServeWorkspace verifies the database binding before admitting any traffic.
// Each handler retains the configuration that passed verification.
func (p Panel) ServeWorkspace(ctx context.Context) (web.Handler, error) {
	if err := p.verify(ctx, p.db); err != nil {
		return nil, err
	}
	return p.handler()
}

// WorkspaceHosts routes only explicitly configured local origins. Separate
// hosts keep the host-only session cookies independent even in one browser.
func WorkspaceHosts(handlers map[string]web.Handler) ([]string, web.Handler, error) {
	if len(handlers) == 0 {
		return nil, nil, errors.New("no workspaces")
	}
	byHost := map[string]web.Handler{}
	hosts := []string{}
	for name, h := range handlers {
		if h == nil || (name != "" && !slug.MatchString(name)) || (name == "" && len(handlers) > 1) {
			return nil, nil, errors.New("invalid workspace list")
		}
		names := []string{name + ".localhost:18444"}
		if name == "" {
			names = []string{"localhost:18444", "127.0.0.1:18444"}
		}
		for _, n := range names {
			hosts = append(hosts, n)
			byHost[n] = h
		}
	}
	return hosts, func(w *web.Response, r *web.Request) {
		h := byHost[strings.ToLower(r.Host)]
		if h == nil {
			web.Error(w, "Unknown workspace", 404)
			return
		}
		h(w, r)
	}, nil
}
