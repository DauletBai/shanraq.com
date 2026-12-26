package admin

import (
	"database/sql"
	"encoding/json"
	"time"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
)

type stage struct {
	Level       int        `json:"level"`
	Assigned    string     `json:"assigned,omitempty"`
	Due         time.Time  `json:"due"`
	Active      string     `json:"active,omitempty"`
	Reserved    bool       `json:"reserved,omitempty"`
	BackupUntil *time.Time `json:"backupUntil,omitempty"`
	Escalated   bool       `json:"escalated,omitempty"`
	Reviewer    string     `json:"reviewer,omitempty"`
}

type event struct {
	Stages   []stage   `json:"stages,omitempty"`
	Eligible bool      `json:"eligible"`
	ID       string    `json:"id"`
	Record   string    `json:"record"`
	Kind     string    `json:"kind"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Actor    string    `json:"actor"`
	Outcome  string    `json:"outcome"`
	Reviewer string    `json:"reviewer"`
	When     time.Time `json:"when"`
	Source   string    `json:"source,omitempty"`
}

// The inbox doubles as a durable, per-user notification feed. Opening the
// panel never starts a background poll that keeps an idle session alive.
func (p *Panel) inbox(w *web.Response, r *web.Request) {
	ctx := r.Context()
	i, _ := auth.Current(ctx)
	backups := p.flow.usesBackup()
	active := currentReviewer(backups)
	extra := ""
	if backups {
		extra = `,'backupUntil',CASE WHEN r.backup IS NOT NULL AND r.assigned<>'' THEN r.backup_until END`
	}
	columns := `id,record_id,kind,origin,destination,actor,outcome,coalesce(reviewer,''),coalesce(decided_at,created_at) AS stamp,coalesce(source::text,''),
 (SELECT coalesce(json_agg(json_build_object('level',r.level,'assigned',r.assigned,'active',CASE WHEN r.reviewer IS NULL THEN ` + active + ` END,'due',r.due_at,
 'escalated',coalesce(r.decided_at,statement_timestamp())>=r.due_at,'reviewer',r.reviewer` + extra + `) ORDER BY r.level),'[]')
 FROM shanraq_admin.reviews r WHERE r.event_id=events.id)`
	var rows *sql.Rows
	var err error
	if r.URL.Path == "/notices" {
		rows, err = p.db.QueryContext(ctx, `SELECT `+columns+` FROM shanraq_admin.events
 WHERE model=$1 AND actor=$2 AND reviewer IS NOT NULL AND seen_at IS NULL
 ORDER BY decided_at,id LIMIT 20`, p.name, i.Username)
	} else if r.Param != "" {
		id, ok := positiveID(r.Param)
		if !ok {
			writeError(w, errRejected)
			return
		}
		rows, err = p.db.QueryContext(ctx, `SELECT `+columns+` FROM shanraq_admin.events
  WHERE model=$1 AND record_id=$2 AND ($3 OR actor=$4 OR outcome='waiting') ORDER BY id DESC LIMIT 20`, p.name, id, i.Can("team"), i.Username)
	} else {
		base := `SELECT ` + columns + ` FROM shanraq_admin.events WHERE model=$1 AND ($2 OR actor=$3) AND `
		rows, err = p.db.QueryContext(ctx, `(`+base+`outcome='waiting' ORDER BY (actor=$3),
   EXISTS(SELECT FROM shanraq_admin.reviews r WHERE r.event_id=events.id AND
    (r.reviewer=$3 OR (r.reviewer IS NULL AND (`+active+`) NOT IN ('',$3)))),
   (SELECT due_at FROM shanraq_admin.reviews WHERE event_id=events.id AND reviewer IS NULL) NULLS LAST,
   id LIMIT 20)
  UNION ALL (`+base+`outcome<>'waiting' AND reviewer IS NOT NULL ORDER BY decided_at DESC,id DESC LIMIT 20)`, p.name, i.Can("team"), i.Username)
	}
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	out := []event{}
	for rows.Next() {
		var e event
		var raw []byte
		if err = rows.Scan(&e.ID, &e.Record, &e.Kind, &e.From, &e.To, &e.Actor, &e.Outcome, &e.Reviewer, &e.When, &e.Source, &raw); err != nil || json.Unmarshal(raw, &e.Stages) != nil {
			failure(w)
			return
		}
		e.Eligible = i.Can("team") && e.Actor != i.Username && e.Outcome == "waiting"
		for j, step := range e.Stages {
			if step.Reviewer == i.Username || (step.Reviewer == "" && step.Active != "" && step.Active != i.Username) {
				e.Eligible = false
			}
			e.Stages[j].Reserved = step.Active != ""
			if !i.Can("team") && e.Actor != i.Username {
				e.Stages[j].Active = ""
				e.Stages[j].Assigned = ""
				e.Stages[j].Reviewer = ""
			}
		}
		if !i.Can("team") && e.Actor != i.Username {
			e.Actor = ""
		}
		out = append(out, e)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, out)
}

// Show the owner exactly what was submitted or what would be restored.
// Return field values as JSON strings so that large numeric fields retain precision.
func (p *Panel) previewEvent(w *web.Response, r *web.Request) {
	id, ok := positiveID(r.Param)
	if !ok {
		writeError(w, errRejected)
		return
	}
	var data []byte
	err := p.db.QueryRowContext(r.Context(), `SELECT snapshot FROM shanraq_admin.events
 WHERE model=$1 AND id=$2 AND (outcome='waiting' OR kind IN ('edit','restore'))`, p.name, id).Scan(&data)
	if err != nil {
		writeError(w, err)
		return
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		failure(w)
		return
	}
	values := map[string]string{}
	for _, f := range p.fields {
		if v, ok := raw[f.Name]; ok {
			values[f.Name] = string(v)
		}
	}
	web.JSON(w, 200, values)
}

// A decision is its own notification. No delivery gap or second writer is needed.
func (p *Panel) acknowledge(w *web.Response, r *web.Request) {
	id, ok := positiveID(r.Param)
	if !ok {
		writeError(w, errRejected)
		return
	}
	actor, _ := auth.Subject(r.Context())
	var saved int64
	err := p.db.QueryRowContext(r.Context(), `UPDATE shanraq_admin.events
 SET seen_at=coalesce(seen_at,now())
 WHERE model=$1 AND actor=$2 AND id=$3 AND reviewer IS NOT NULL RETURNING id`, p.name, actor, id).Scan(&saved)
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(204)
}
