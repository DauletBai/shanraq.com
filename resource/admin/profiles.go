package admin

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

// A profile is immutable. The assigned grants are persisted with the account
// revision so existing authentication and revocation apply without a role cache.
type profile struct {
	Name   string   `json:"name"`
	Grants []string `json:"grants"`
}

func (pr profile) valid() bool {
	if !slug.MatchString(pr.Name) || slices.Contains([]string{"owner", "editor", "viewer", "custom"}, pr.Name) || len(pr.Grants) == 0 || len(pr.Grants) > 5 {
		return false
	}
	seen := map[string]bool{}
	for _, g := range pr.Grants {
		if seen[g] || !slices.Contains([]string{"write", "delete", "audit", "import", "export"}, g) {
			return false
		}
		seen[g] = true
	}
	return (!seen["import"] && !seen["delete"]) || seen["write"]
}

func (p *Panel) roleName(role string, perms []string) string {
	if role == p.scope()+".custom" {
		for _, g := range perms {
			if name, ok := strings.CutPrefix(g, "profile."); ok {
				return name
			}
		}
	}
	return strings.TrimPrefix(role, p.scope()+".")
}

func (p *Panel) resolve(ctx context.Context, tx *sql.Tx, name string) (auth.Access, error) {
	if name == "editor" || name == "viewer" {
		return auth.Access{Roles: []string{p.scope() + "." + name}}, nil
	}
	var raw []byte
	pr := profile{Name: name}
	err := tx.QueryRowContext(ctx, "SELECT grants FROM shanraq_admin.profiles WHERE model=$1 AND name=$2", p.scope(), name).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Access{}, auth.ErrAccess
	}
	if err != nil {
		return auth.Access{}, err
	}
	if json.Unmarshal(raw, &pr.Grants) != nil || !pr.valid() {
		return auth.Access{}, auth.ErrAccess
	}
	return auth.Access{Roles: []string{p.scope() + ".custom"}, Permissions: append(pr.Grants, "profile."+name)}, nil
}

func (p *Panel) profiles(w *web.Response, r *web.Request) {
	rows, err := p.db.QueryContext(r.Context(), "SELECT name,grants FROM shanraq_admin.profiles WHERE model=$1 ORDER BY name", p.scope())
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	list := []profile{}
	for rows.Next() {
		var pr profile
		var raw []byte
		if rows.Scan(&pr.Name, &raw) != nil || json.Unmarshal(raw, &pr.Grants) != nil || !pr.valid() {
			failure(w)
			return
		}
		list = append(list, pr)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, list)
}

func (p *Panel) addProfile(w *web.Response, r *web.Request) {
	var pr profile
	if json.Unmarshal(r.Body, &pr, json.RejectUnknownMembers(true)) != nil || !pr.valid() {
		web.Error(w, "Check role and grants", 400)
		return
	}
	raw, _ := json.Marshal(pr.Grants)
	ctx := r.Context()
	actor, _ := auth.Subject(ctx)
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT INTO shanraq_admin.profiles(model,name,grants) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.scope(), pr.Name, string(raw))
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return auth.ErrConflict
		}
		return p.log(ctx, tx, actor, "profile", pr.Name)
	})
	if errors.Is(err, auth.ErrConflict) {
		web.Error(w, "Role already exists", 409)
		return
	}
	if err != nil {
		failure(w)
		return
	}
	w.WriteHeader(204)
}

// Only accepts table names validated by NewPanel. Audit keys are bound values.
func statsQuery(name string, param int) string {
	return fmt.Sprintf(`SELECT $%[1]d::text, (SELECT count(*) FROM "%[2]s"),
 count(*) FILTER (WHERE action='POST'), count(*) FILTER (WHERE action='PUT'),
 count(*) FILTER (WHERE action='DELETE') FROM shanraq_admin.audit
 WHERE model=$%[1]d AND occurred_at>=now()-interval '24 hours'`, param, name)
}

func (p *Panel) stats(w *web.Response, r *web.Request) {
	var total, created, updated, removed int64
	var name string
	err := p.db.QueryRowContext(r.Context(), statsQuery(p.name, 1), p.name).Scan(&name, &total, &created, &updated, &removed)
	if err != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, map[string]int64{"total": total, "created": created, "updated": updated, "removed": removed})
}
