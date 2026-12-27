package admin

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

// DirectoryBatch contains explicit changes from a trusted operator or connector.
// Missing accounts are never changed. Version increases separately per subject.
type DirectoryBatch struct {
	Tenant   string            `json:"tenant"`
	Issuer   string            `json:"issuer"`
	ClientID string            `json:"client_id"`
	Changes  []DirectoryChange `json:"changes"`
}

// DirectoryChange binds an immutable provider subject to a new staff account.
// InitialPassword is for first enrollment only. Active must always be explicit.
type DirectoryChange struct {
	Subject         string `json:"subject"`
	Username        string `json:"username"`
	Version         int64  `json:"version"`
	Role            string `json:"role"`
	Active          *bool  `json:"active"`
	InitialPassword string `json:"initial_password,omitempty"`
}

var errDirectory = errors.New("admin: check directory source, company, identity, role and revision")

const directoryDDL = `CREATE TABLE IF NOT EXISTS shanraq_admin.directory (
 subject text COLLATE "C" PRIMARY KEY,
 issuer text NOT NULL,
 client_id text NOT NULL,
 username text NOT NULL UNIQUE REFERENCES shanraq_admin.accounts(username),
 version bigint NOT NULL CHECK (version>0),
 role text NOT NULL CHECK (role IN ('viewer','editor')),
 active boolean NOT NULL
)`

func (p *Panel) directoryConfig(c auth.OpenIDConfig) (auth.OpenIDConfig, error) {
	if c.Users != nil || c.ResolveSubject != nil || !p.matchesCallback(c.RedirectURI) {
		return c, errDirectory
	}
	c.ResolveSubject = func(ctx context.Context, sub string) (string, error) {
		var user string
		err := p.db.QueryRowContext(ctx, `SELECT username FROM shanraq_admin.directory
 WHERE subject=$1 AND issuer=$2 AND client_id=$3 AND active`, sub, c.Issuer, c.ClientID).Scan(&user)
		return user, err
	}
	return c, nil
}

// ServeWithDirectory resolves verified OpenID subjects from this company's
// directory. Provision the first batch before starting the server.
func (s *Suite) ServeWithDirectory(ctx context.Context, c auth.OpenIDConfig) (web.Handler, error) {
	if len(s.panels) == 0 {
		return nil, errDirectory
	}
	p := s.panels[0]
	c, err := p.directoryConfig(c)
	if err != nil {
		return nil, err
	}
	if err = checkSource(ctx, p.db, c); err != nil {
		return nil, errDirectory
	}
	return s.ServeWithOpenID(ctx, c)
}

func checkSource(ctx context.Context, db rowReader, c auth.OpenIDConfig) error {
	var mismatch bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shanraq_admin.directory WHERE issuer<>$1 OR client_id<>$2)`, c.Issuer, c.ClientID).Scan(&mismatch); err != nil || mismatch {
		return errDirectory
	}
	return nil
}

// SyncDirectory applies one trusted batch atomically. Run outside the HTTP
// server. It never adopts existing accounts or grants owner privileges.
func (s *Suite) SyncDirectory(ctx context.Context, c auth.OpenIDConfig, b DirectoryBatch) error {
	if len(s.panels) == 0 {
		return errDirectory
	}
	p := s.panels[0]
	c, err := p.directoryConfig(c)
	if err != nil || b.Tenant != p.workspace || b.Issuer != c.Issuer || b.ClientID != c.ClientID || len(b.Changes) == 0 || len(b.Changes) > 100 {
		return errDirectory
	}
	if err = c.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool)
	for _, x := range b.Changes {
		if !auth.ValidOpenIDSubject(x.Subject) || seen[x.Subject] || x.Username == "" || x.Username != strings.ToLower(strings.TrimSpace(x.Username)) || x.Version < 1 || x.Active == nil || (x.Role != "editor" && x.Role != "viewer") {
			return errDirectory
		}
		seen[x.Subject] = true
	}
	return postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		if err := p.verify(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(813090312)"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, directoryDDL); err != nil {
			return err
		}
		if err := checkSource(ctx, tx, c); err != nil {
			return err
		}
		for _, x := range b.Changes {
			if err := p.applyIdentity(ctx, tx, c, x); err != nil {
				return err
			}
		}
		return nil
	})
}

func (p *Panel) applyIdentity(ctx context.Context, tx *sql.Tx, c auth.OpenIDConfig, x DirectoryChange) error {
	sessions, err := p.sessions(tx, x.Role)
	if err != nil {
		return err
	}
	var version int64
	var user, role string
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT username,version,role,active FROM shanraq_admin.directory WHERE subject=$1 FOR UPDATE`, x.Subject).Scan(&user, &version, &role, &active)
	action := "provision."
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if !*x.Active || x.InitialPassword == "" {
			return errDirectory
		}
		if err = sessions.CreateUser(ctx, x.Username, x.InitialPassword); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO shanraq_admin.staff(scope,username,department,manager,policy)
 VALUES($1,$2,'','','{"fullRole":false,"sections":[]}')`, p.scope(), x.Username); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO shanraq_admin.directory(subject,issuer,client_id,username,version,role,active)
 VALUES($1,$2,$3,$4,$5,$6,true)`, x.Subject, c.Issuer, c.ClientID, x.Username, x.Version, x.Role)
	case err != nil:
		return err
	default:
		if x.Username != user || x.Version < version {
			return errDirectory
		}
		if x.Version == version {
			if role == x.Role && active == *x.Active {
				return nil
			}
			return errDirectory
		}
		if x.InitialPassword != "" {
			return errDirectory
		}
		current, disabled, e := p.lockMember(ctx, tx, user)
		if e != nil {
			return e
		}
		if current != role {
			return errDirectory
		}
		if role != x.Role {
			if err = sessions.SetAccess(ctx, user, auth.Access{Roles: []string{p.scope() + "." + x.Role}}); err != nil {
				return err
			}
		}
		action = "sync."
		if active != *x.Active {
			action = "disable."
			if *x.Active {
				action = "enable."
			}
			if disabled == *x.Active {
				if err = sessions.SetDisabled(ctx, user, !*x.Active); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE shanraq_admin.directory SET version=$2,role=$3,active=$4 WHERE subject=$1`, x.Subject, x.Version, x.Role, *x.Active)
	}
	if err != nil {
		return err
	}
	return p.log(ctx, tx, "@directory", action+x.Role, x.Username)
}

// A local owner may suspend a member, but cannot override a directory
// suspension or change the directory role via the team endpoint.
func checkDirectoryChange(ctx context.Context, tx *sql.Tx, user string, roleChange, enable bool) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('shanraq_admin.directory') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return err
	}
	var active bool
	err := tx.QueryRowContext(ctx, "SELECT active FROM shanraq_admin.directory WHERE username=$1", user).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if roleChange || (enable && !active) {
		return auth.ErrAccess
	}
	return nil
}
