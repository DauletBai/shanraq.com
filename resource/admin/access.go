package admin

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

const staffSQL = `CREATE TABLE IF NOT EXISTS shanraq_admin.staff (
 scope text NOT NULL,
 username text NOT NULL,
 department text NOT NULL,
 manager text NOT NULL,
 policy jsonb NOT NULL,
 revision bigint NOT NULL DEFAULT 1,
 PRIMARY KEY (scope,username)
)`

// InstallAccess prepares an existing workspace without changing any grants.
func (s *Suite) InstallAccess(ctx context.Context) error {
	if len(s.panels) == 0 {
		return errors.New("admin: empty suite")
	}
	return postgres.Transaction(ctx, s.panels[0].db, func(tx *sql.Tx) error {
		if err := s.panels[0].verify(ctx, tx); err != nil {
			return err
		}
		return s.installAccess(ctx, tx)
	})
}

// Copy the original role behavior only during the first schema upgrade.
// Missing rows after installation must never restore full role permissions.
func (s *Suite) installAccess(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(813090311)"); err != nil {
		return err
	}
	var installed bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('shanraq_admin.staff') IS NOT NULL").Scan(&installed); err != nil || installed {
		return err
	}
	if _, err := tx.ExecContext(ctx, staffSQL); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO shanraq_admin.staff(scope,username,department,manager,policy)
 SELECT $1,username,'','','{"fullRole":true,"sections":[]}' FROM shanraq_admin.accounts
 WHERE split_part(roles->>0,'.',1)=$1 AND roles->>0<>($1||'.owner')`, s.scope)
	return err
}

type sectionGrant struct {
	Model  string     `json:"model"`
	Fields []string   `json:"fields"`
	IDs    []string   `json:"ids"`
	Edit   bool       `json:"edit"`
	Until  *time.Time `json:"until"`
}

type staffPolicy struct {
	FullRole bool           `json:"fullRole"`
	Sections []sectionGrant `json:"sections"`
}

type assignment struct {
	Username   string      `json:"username"`
	Department string      `json:"department"`
	Manager    string      `json:"manager"`
	Revision   int64       `json:"revision"`
	Policy     staffPolicy `json:"policy"`
}

func (s *Suite) section(name string) *Panel {
	for _, p := range s.panels {
		if p.name == name {
			return p
		}
	}
	return nil
}

// Partial views cannot safely replace a complete record or resolve relations.
func (p *Panel) editable() bool {
	return p.flow == nil && len(p.links) == 0 && !slices.ContainsFunc(p.fields, func(f Field) bool { return f.Target != "" })
}

func (s *Suite) valid(policy staffPolicy) bool {
	if policy.FullRole {
		return len(policy.Sections) == 0
	}
	seen := map[string]bool{}
	for _, g := range policy.Sections {
		p := s.section(g.Model)
		if p == nil || seen[g.Model] || len(g.Fields) == 0 || !validIDs(g.IDs) {
			return false
		}
		seen[g.Model] = true
		for j, f := range g.Fields {
			if f == "id" || !p.hasColumn(f) || slices.Contains(g.Fields[:j], f) {
				return false
			}
		}
		if g.Edit && (!p.editable() || len(g.IDs) > 0 || len(g.Fields) != len(p.fields)) {
			return false
		}
	}
	return true
}

func (p *Panel) assignment(ctx context.Context, db postgres.DBTX, user string) (assignment, time.Time, error) {
	a := assignment{Username: user}
	var now time.Time
	var data []byte
	err := db.QueryRowContext(ctx, `SELECT statement_timestamp(), coalesce(s.department,''), coalesce(s.manager,''),coalesce(s.revision,0),s.policy
 FROM shanraq_admin.accounts a LEFT JOIN shanraq_admin.staff s ON s.scope=$1 AND s.username=a.username
 WHERE a.username=$2 AND jsonb_array_length(a.roles)=1 AND split_part(a.roles->>0,'.',1)=$1
 AND a.roles->>0<>($1||'.owner')`, p.scope(), user).Scan(&now, &a.Department, &a.Manager, &a.Revision, &data)
	if err == nil && a.Revision > 0 {
		err = json.Unmarshal(data, &a.Policy, json.RejectUnknownMembers(true))
	}
	return a, now, err
}

func (p *Panel) getAccess(w *web.Response, r *web.Request) {
	a, _, err := p.assignment(r.Context(), p.db, r.URL.Query().Get("user"))
	if errors.Is(err, sql.ErrNoRows) {
		web.Error(w, "Unknown member", 404)
		return
	}
	if err != nil {
		failure(w)
		return
	}
	var sections []map[string]any
	for _, q := range p.suite.panels {

		sections = append(sections, map[string]any{"model": q.name, "fields": q.fields, "editable": q.editable()})
	}
	web.JSON(w, 200, map[string]any{"member": a, "sections": sections})
}

// Only direct supervisors are stored. The reporting tree never confers access.
func (p *Panel) checkManager(ctx context.Context, tx *sql.Tx, a assignment) error {
	if a.Manager == "" {
		return nil
	}
	var ok bool
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE chain(name) AS (
 SELECT username FROM shanraq_admin.accounts WHERE username=$2 AND NOT disabled AND split_part(roles->>0,'.',1)=$1
 UNION SELECT s.manager FROM shanraq_admin.staff s JOIN chain c ON s.username=c.name WHERE s.scope=$1 AND s.manager<>''
 ) SELECT count(*)>0 AND NOT coalesce(bool_or(name=$3),false) FROM chain`, p.scope(), a.Manager, a.Username).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errRejected
	}
	return nil
}

func (p *Panel) saveAccess(w *web.Response, r *web.Request) {
	var a assignment
	if json.Unmarshal(r.Body, &a, json.RejectUnknownMembers(true)) != nil || a.Username == "" || utf8.RuneCountInString(a.Department) > 80 || strings.IndexFunc(a.Department, unicode.IsControl) >= 0 || !p.suite.valid(a.Policy) {
		web.Error(w, "Invalid assignment", 400)
		return
	}
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		// Serialize hierarchy updates, including changes to different employees.
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(813090311)"); err != nil {
			return err
		}
		before, now, err := p.assignment(ctx, tx, a.Username)
		if err != nil {
			return err
		}
		if before.Revision != a.Revision {
			return errStale
		}
		if err = p.checkManager(ctx, tx, a); err != nil {
			return err
		}
		for _, g := range a.Policy.Sections {
			if g.Until != nil && (!g.Until.After(now) || g.Until.After(now.Add(90*24*time.Hour))) {
				return errRejected
			}
		}
		data, err := json.Marshal(a.Policy)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO shanraq_admin.staff(scope,username,department,manager,policy) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(scope,username) DO UPDATE SET department=excluded.department,manager=excluded.manager,policy=excluded.policy,revision=staff.revision+1`, p.scope(), a.Username, strings.TrimSpace(a.Department), a.Manager, data); err != nil {
			return err
		}
		action := "restrict"
		if a.Policy.FullRole {
			action = "unrestrict"
		} else if len(a.Policy.Sections) == 0 {
			action = "revoke"
		} else if slices.ContainsFunc(a.Policy.Sections, func(g sectionGrant) bool { return g.Until != nil }) {
			action = "delegate"
		}
		return p.log(ctx, tx, actor, action, a.Username)
	})
	switch {
	case err == nil:
		w.WriteHeader(204)
	case errors.Is(err, sql.ErrNoRows):
		web.Error(w, "Unknown member", 404)
	case errors.Is(err, errStale):
		web.Error(w, "Reload access", 412)
	case errors.Is(err, errRejected):
		web.JSON(w, 422, map[string]string{"error": "invalid_assignment"})
	default:
		failure(w)
	}
}

type routeAccess uint8

const (
	roleOnly routeAccess = iota
	describe
	browse
	modify
)

// Run after session and MFA verification. New endpoints default to roleOnly.
func (p *Panel) enforce(kind routeAccess, next web.Handler) web.Handler {
	if p.suite == nil {
		return next
	}
	return func(w *web.Response, r *web.Request) {
		i, ok := auth.Current(r.Context())
		if !ok || len(i.Roles) != 1 {
			web.Error(w, "Invalid identity", 403)
			return
		}
		if i.Roles[0] == p.scope()+".owner" {
			next(w, r)
			return
		}
		a, now, err := p.assignment(r.Context(), p.db, i.Username)
		if err != nil {
			failure(w)
			return
		}
		if a.Policy.FullRole && len(a.Policy.Sections) == 0 {
			next(w, r)
			return
		}
		if kind == roleOnly || !p.suite.valid(a.Policy) {
			web.Error(w, "Restricted access", 403)
			return
		}
		var grant *sectionGrant
		var names []string
		for j, g := range a.Policy.Sections {
			if g.Until != nil && !now.Before(*g.Until) {
				continue
			}
			names = append(names, g.Model)
			if g.Model == p.name || (kind == describe && len(r.Header.Values("X-Shanraq-Model")) == 0 && grant == nil) {
				grant = &a.Policy.Sections[j]
			}
		}
		if grant == nil {
			web.JSON(w, 403, map[string]string{"error": "section_denied"})
			return
		}
		if kind == modify {
			if !grant.Edit || !i.Can("write") {
				web.Error(w, "Read only", 403)
				return
			}
			next(w, r)
			return
		}
		source := p.suite.section(grant.Model)
		view := *source
		view.fields = nil
		view.grant = grant
		for _, name := range grant.Fields {
			for _, f := range source.fields {
				if f.Name == name {
					f.Target = ""
					view.fields = append(view.fields, f)
					break
				}
			}
		}
		if kind == browse {
			view.list(w, r)
			return
		}
		permissions := []string{"read"}
		if grant.Edit && i.Can("write") {
			permissions = append(permissions, "write")
		}
		web.JSON(w, 200, map[string]any{
			"suite": map[string]any{"name": p.suite.name, "models": names, "incoming": []string{}, "restricted": true},
			"name":  view.name, "fields": view.fields, "role": p.roleName(i.Roles[0], i.Permissions), "workspace": p.workspace,
			"links": []Field{}, "permissions": permissions, "username": i.Username,
		})
	}
}
