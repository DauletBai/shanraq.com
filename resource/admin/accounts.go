package admin

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

// Only rewrite the framework's fixed auth SQL, never a user-provided query
// or an argument. Public application sessions cannot authenticate an admin.
type accountDB struct{ postgres.DBTX }

func adminSQL(q string) string { return strings.ReplaceAll(q, "shanraq.", "shanraq_admin.") }
func (a accountDB) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return a.DBTX.ExecContext(ctx, adminSQL(q), args...)
}
func (a accountDB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return a.DBTX.QueryContext(ctx, adminSQL(q), args...)
}
func (a accountDB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return a.DBTX.QueryRowContext(ctx, adminSQL(q), args...)
}

const auditSQL = `
CREATE TABLE shanraq_admin.audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 model text NOT NULL,
 actor text NOT NULL,
 action text NOT NULL,
 target text NOT NULL
);
CREATE INDEX audit_recent ON shanraq_admin.audit(model,id DESC);`

func (p *Panel) sessions(db postgres.DBTX, role string) (*auth.Sessions, error) {
	prefix := p.scope() + "."
	opts := auth.SessionOptions{SecurityKey: p.key, IdleTimeout: 15 * time.Minute, Roles: map[string][]string{
		prefix + "owner":  {"read", "write", "delete", "team", "audit", "import", "export"},
		prefix + "custom": {"read"},
		prefix + "editor": {"read", "write"},
		prefix + "viewer": {"read"},
	}}
	if role != "" {
		opts.DefaultRoles = []string{prefix + role}
	}
	return auth.NewSessions(auth.NewSessionStore(accountDB{db}), opts)
}

// Bootstrap installs the isolated account schema once and creates a new
// owner. Never upgrades, resets or reassigns an existing username.
func (p *Panel) Bootstrap(ctx context.Context, user, password string) error {
	return p.bootstrap(ctx, user, password, []*Panel{p})
}

func (p *Panel) bootstrap(ctx context.Context, user, password string, panels []*Panel) error {
	return postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(813090310)"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT to_regnamespace('shanraq_admin') IS NOT NULL").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.ExecContext(ctx, "CREATE SCHEMA shanraq_admin;\n"+adminSQL(postgres.SessionsSQL+"\n"+postgres.SecuritySQL)+auditSQL); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, workspaceDDL); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO shanraq_admin.workspace(name) VALUES ($1)", p.workspace); err != nil {
				return err
			}
		}
		if p.suite != nil {
			if err := p.suite.installAccess(ctx, tx); err != nil {
				return err
			}
		}
		for _, panel := range panels {
			if err := panel.installFlow(ctx, tx); err != nil {
				return err
			}
			if err := panel.verify(ctx, tx); err != nil {
				return err
			}
		}
		s, err := p.sessions(tx, "owner")
		if err != nil {
			return err
		}
		if err = s.CreateUser(ctx, user, password); err != nil {
			return err
		}
		return p.log(ctx, tx, "bootstrap", "owner", strings.ToLower(strings.TrimSpace(user)))
	})
}
func (p *Panel) log(ctx context.Context, tx *sql.Tx, actor, action, target string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO shanraq_admin.audit(model,actor,action,target) VALUES($1,$2,$3,$4)`, p.name, actor, action, target)
	return err
}

type member struct {
	Username        string `json:"username"`
	Role            string `json:"role"`
	Disabled        bool   `json:"disabled"`
	MFA             bool   `json:"mfa"`
	Department      string `json:"department,omitempty"`
	Manager         string `json:"manager,omitempty"`
	Limited         bool   `json:"limited,omitempty"`
	DirectoryActive *bool  `json:"directoryActive,omitempty"`
}

func (p *Panel) team(w *web.Response, r *web.Request) {
	columns, join := ",'','',false", ""
	if p.suite != nil {
		columns = `,coalesce(s.department,''),coalesce(s.manager,''),coalesce(s.policy->>'fullRole','false')='false'`
		join = ` LEFT JOIN shanraq_admin.staff s ON a.username=s.username AND s.scope=$1`
	}
	var installed bool
	if p.suite != nil {
		if err := p.db.QueryRowContext(r.Context(), "SELECT to_regclass('shanraq_admin.directory') IS NOT NULL").Scan(&installed); err != nil {
			failure(w)
			return
		}
	}
	if installed {
		columns += ",d.active"
		join += " LEFT JOIN shanraq_admin.directory d ON d.username=a.username"
	} else {
		columns += ",NULL::boolean"
	}
	rows, err := p.db.QueryContext(r.Context(), `SELECT a.username,roles->>0,disabled,totp_key<>'',permissions`+columns+` FROM shanraq_admin.accounts a`+join+`
 WHERE split_part(roles->>0,'.',1)=$1 AND a.username>$2 ORDER BY a.username LIMIT 21`, p.scope(), r.URL.Query().Get("after"))
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	out := []member{}
	for rows.Next() {
		var m member
		var grants []byte
		var perms []string
		if rows.Scan(&m.Username, &m.Role, &m.Disabled, &m.MFA, &grants, &m.Department, &m.Manager, &m.Limited, &m.DirectoryActive) != nil || json.Unmarshal(grants, &perms) != nil {
			failure(w)
			return
		}
		m.Role = p.roleName(m.Role, perms)
		out = append(out, m)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, out)
}

// Lock the account in the same transaction as the change. A username alone
// must never authorize operations on another scope or on an owner.
func (p *Panel) lockMember(ctx context.Context, tx *sql.Tx, user string) (string, bool, error) {
	var raw []byte
	var role string
	var disabled bool
	err := tx.QueryRowContext(ctx, `SELECT roles->>0,disabled,permissions FROM shanraq_admin.accounts
 WHERE username=$1 AND jsonb_array_length(roles)=1 FOR UPDATE`, user).Scan(&role, &disabled, &raw)
	if err != nil {
		return "", false, err
	}
	switch role {
	case p.scope() + ".editor", p.scope() + ".viewer", p.scope() + ".custom":
	default:
		return "", false, auth.ErrAccess
	}
	var perms []string
	if err = json.Unmarshal(raw, &perms); err != nil {
		return "", false, err
	}
	return p.roleName(role, perms), disabled, nil
}

func (p *Panel) endSessions(w *web.Response, r *web.Request) {
	ctx := r.Context()
	actor, ok := auth.Current(ctx)
	if !ok || len(actor.Roles) != 1 || actor.Roles[0] != p.scope()+".owner" {
		web.Error(w, "Forbidden", 403)
		return
	}
	var in struct {
		Username string `json:"username"`
	}
	if json.Unmarshal(r.Body, &in, json.RejectUnknownMembers(true)) != nil ||
		in.Username == "" || in.Username != strings.ToLower(strings.TrimSpace(in.Username)) || actor.Username == in.Username {
		web.Error(w, "Invalid account", 400)
		return
	}
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		if _, _, err := p.lockMember(ctx, tx, in.Username); err != nil {
			return err
		}
		s, err := p.sessions(tx, "")
		if err != nil {
			return err
		}
		if err = s.RevokeAll(ctx, in.Username); err != nil {
			return err
		}
		return p.log(ctx, tx, actor.Username, "signout", in.Username)
	})
	switch {
	case err == nil:
		w.WriteHeader(204)
	case errors.Is(err, auth.ErrAccess), errors.Is(err, sql.ErrNoRows):
		web.Error(w, "Forbidden", 403)
	default:
		failure(w)
	}
}

func (p *Panel) change(w *web.Response, r *web.Request) {
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
		Password string `json:"password"`
		Disabled *bool  `json:"disabled"`
		FullRole *bool  `json:"fullRole"`
	}
	actor, _ := auth.Subject(r.Context())
	create := r.Method == "POST"
	if json.Unmarshal(r.Body, &in, json.RejectUnknownMembers(true)) != nil || in.Username == "" || in.Username != strings.ToLower(strings.TrimSpace(in.Username)) || actor == in.Username ||
		!slug.MatchString(in.Role) || (in.FullRole != nil && (!create || p.suite == nil)) || (create && (in.Disabled != nil || in.Password == "")) || (!create && (in.Disabled == nil || in.Password != "")) {
		web.Error(w, "Invalid account change", 400)
		return
	}
	ctx := r.Context()
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		access, err := p.resolve(ctx, tx, in.Role)
		if err != nil {
			return err
		}
		s, err := p.sessions(tx, strings.TrimPrefix(access.Roles[0], p.scope()+"."))
		if err != nil {
			return err
		}
		action := "invite."
		if create {
			if err = s.CreateUser(ctx, in.Username, in.Password); err != nil {
				return err
			}
			if p.suite != nil {
				if _, err = tx.ExecContext(ctx, `INSERT INTO shanraq_admin.staff(scope,username,department,manager,policy)
 VALUES($1,$2,'','',jsonb_build_object('fullRole',$3::boolean,'sections','[]'::jsonb))`, p.scope(), in.Username, in.FullRole != nil && *in.FullRole); err != nil {
					return err
				}
			}
			if len(access.Permissions) > 0 {
				if err = s.SetAccess(ctx, in.Username, access); err != nil {
					return err
				}
			}
		} else {
			role, disabled, err := p.lockMember(ctx, tx, in.Username)
			if err != nil {
				return err
			}
			if err = checkDirectoryChange(ctx, tx, in.Username, role != in.Role, !*in.Disabled); err != nil {
				return err
			}
			if disabled == *in.Disabled && role == in.Role {
				return nil
			}
			if role != in.Role {
				if err = s.SetAccess(ctx, in.Username, access); err != nil {
					return err
				}
			}
			if disabled != *in.Disabled {
				if err = s.SetDisabled(ctx, in.Username, *in.Disabled); err != nil {
					return err
				}
			}
			action = "role."
			if disabled && !*in.Disabled {
				action = "enable."
			}
			if !disabled && *in.Disabled {
				action = "disable."
			}
		}
		return p.log(ctx, tx, actor, action+in.Role, in.Username)
	})
	switch {
	case err == nil:
		w.WriteHeader(204)
	case errors.Is(err, auth.ErrUserExists), errors.Is(err, auth.ErrConflict):
		web.Error(w, "Account conflict", 409)
	case errors.Is(err, auth.ErrAccess), errors.Is(err, sql.ErrNoRows):
		web.Error(w, "Forbidden", 403)
	case errors.Is(err, auth.ErrUsername), errors.Is(err, auth.ErrPassword):
		web.Error(w, "Check username and password", 422)
	default:
		failure(w)
	}
}
func (p *Panel) audit(w *web.Response, r *web.Request) {
	names := []string{p.name}
	if p.suite != nil {
		names = nil
		for _, panel := range p.suite.panels {
			names = append(names, panel.name)
		}
	}
	rows, err := p.db.QueryContext(r.Context(), `SELECT occurred_at,model,actor,action,target FROM shanraq_admin.audit WHERE model=ANY($1::text[]) ORDER BY id DESC LIMIT 50`, names)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	type event struct {
		At                           time.Time
		Model, Actor, Action, Target string
	}
	out := []event{}
	for rows.Next() {
		var e event
		if rows.Scan(&e.At, &e.Model, &e.Actor, &e.Action, &e.Target) != nil {
			failure(w)
			return
		}
		out = append(out, e)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, out)
}
