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
	prefix := p.name + "."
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
		if err := p.installFlow(ctx, tx); err != nil {
			return err
		}
		if err := p.verify(ctx, tx); err != nil {
			return err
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
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
	MFA      bool   `json:"mfa"`
}

func (p *Panel) team(w *web.Response, r *web.Request) {
	rows, err := p.db.QueryContext(r.Context(), `SELECT username,roles->>0,disabled,totp_key<>'',permissions FROM shanraq_admin.accounts
 WHERE split_part(roles->>0,'.',1)=$1 AND username>$2 ORDER BY username LIMIT 21`, p.name, r.URL.Query().Get("after"))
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
		if rows.Scan(&m.Username, &m.Role, &m.Disabled, &m.MFA, &grants) != nil || json.Unmarshal(grants, &perms) != nil {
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

func (p *Panel) change(w *web.Response, r *web.Request) {
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
		Password string `json:"password"`
		Disabled *bool  `json:"disabled"`
	}
	actor, _ := auth.Subject(r.Context())
	create := r.Method == "POST"
	if json.Unmarshal(r.Body, &in, json.RejectUnknownMembers(true)) != nil || in.Username == "" || in.Username != strings.ToLower(strings.TrimSpace(in.Username)) || actor == in.Username ||
		!slug.MatchString(in.Role) || (create && (in.Disabled != nil || in.Password == "")) || (!create && (in.Disabled == nil || in.Password != "")) {
		web.Error(w, "Invalid account change", 400)
		return
	}
	ctx := r.Context()
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		access, err := p.resolve(ctx, tx, in.Role)
		if err != nil {
			return err
		}
		s, err := p.sessions(tx, strings.TrimPrefix(access.Roles[0], p.name+"."))
		if err != nil {
			return err
		}
		action := "invite."
		if create {
			if err = s.CreateUser(ctx, in.Username, in.Password); err != nil {
				return err
			}
			if len(access.Permissions) > 0 {
				if err = s.SetAccess(ctx, in.Username, access); err != nil {
					return err
				}
			}
		} else {
			var raw []byte
			var perms []string
			var role string
			var disabled bool
			if err = tx.QueryRowContext(ctx, `SELECT roles->>0,disabled,permissions FROM shanraq_admin.accounts
    WHERE username=$1 AND jsonb_array_length(roles)=1 FOR UPDATE`, in.Username).Scan(&role, &disabled, &raw); err != nil {
				return err
			}
			if role != p.name+".editor" && role != p.name+".viewer" && role != p.name+".custom" {
				return auth.ErrAccess
			}
			if err = json.Unmarshal(raw, &perms); err != nil {
				return err
			}
			role = p.roleName(role, perms)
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
	rows, err := p.db.QueryContext(r.Context(), `SELECT occurred_at,actor,action,target FROM shanraq_admin.audit WHERE model=$1 ORDER BY id DESC LIMIT 50`, p.name)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	type event struct {
		At                    time.Time
		Actor, Action, Target string
	}
	out := []event{}
	for rows.Next() {
		var e event
		if rows.Scan(&e.At, &e.Actor, &e.Action, &e.Target) != nil {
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
