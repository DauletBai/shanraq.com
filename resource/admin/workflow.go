package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"
	"strconv"

	shnrq "shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
)

// Workflow restricts a required enum. Only records in Initial can be edited.
// Configure before Bootstrap, Upgrade or ServeWorkspace.
type Workflow struct {
	Field   string       `json:"field"`
	Initial string       `json:"initial"`
	Rules   []Transition `json:"rules"`
	// CustomerField enables a name directory for a required reference to customers.
	CustomerField string `json:"customerField,omitempty"`
	// Reference identifies an immutable business key. Enforce uniqueness in SQL.
	Reference string `json:"reference,omitempty"`
	// Notify keeps each decision unread for its requester until acknowledged.
	// OnApplied names a registered, nonperiodic task reserved for committed transitions.
	OnApplied string `json:"onApplied,omitempty"`
	Notify    bool   `json:"notify,omitempty"`
}

// Transition allows a single directed change. Approval requires a different owner.
type Transition struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	Reviews  []Review `json:"reviews,omitempty"`
	Approval bool     `json:"approval"`
}

// CheckWorkflow validates an offline model using the same checks as a panel
// without registered tasks. It does not contact PostgreSQL.
func CheckWorkflow(fields, links []Field, w Workflow) error {
	p := &Panel{fields: fields}
	if err := p.Workspace("", links); err != nil {
		return err
	}
	return p.Workflow(w)
}

// Workflow binds the model to a validated, private copy of the transition graph.
func (p *Panel) Workflow(w Workflow) error {
	var options []string
	customerOK, referenceOK := w.CustomerField == "", w.Reference == ""
	for _, f := range p.fields {
		if f.Name == w.CustomerField && f.Kind == "ref" && f.Target == "customers" && !f.Nullable && p.name != f.Target {
			customerOK = true
		}
		if f.Name == w.Reference && f.Kind == "string" && !f.Nullable {
			referenceOK = true
		}
		if f.Name == w.Field && f.Kind == "enum" && !f.Nullable {
			options = f.Options
		}
	}
	if !customerOK || !referenceOK {
		return errors.New("admin: workflow requires a customers reference and a text business key when configured")
	}
	if len(p.links) != 0 || w.Initial == "" || !slices.Contains(options, w.Initial) || len(w.Rules) == 0 {
		return errors.New("admin: workflow requires a non-null enum, initial state, rules and no join tables")
	}
	if w.OnApplied != "" && !slices.ContainsFunc(p.tasks, func(t Task) bool { return t.Name == w.OnApplied && t.Every == 0 }) {
		return errors.New("admin: register a dedicated nonperiodic workflow task first")
	}
	w.Rules = slices.Clone(w.Rules)
	for i, rule := range w.Rules {
		if err := p.validateReviews(rule); err != nil {
			return err
		}
		w.Rules[i].Reviews = slices.Clone(rule.Reviews)
	}
	seen := map[[2]string]bool{}
	reachable := map[string]bool{w.Initial: true}
	for _, rule := range w.Rules {
		edge := [2]string{rule.From, rule.To}
		if seen[edge] || rule.From == rule.To || rule.From == "" || rule.To == "" || !slices.Contains(options, rule.From) || !slices.Contains(options, rule.To) {
			return errors.New("admin: invalid workflow transition")
		}
		seen[edge] = true
	}
	for range len(options) {
		for _, rule := range w.Rules {
			if reachable[rule.From] {
				reachable[rule.To] = true
			}
		}
	}
	for _, rule := range w.Rules {
		if !reachable[rule.From] {
			return errors.New("admin: unreachable workflow transition")
		}
	}
	p.flow = &w
	return nil
}

const flowDDL = `
CREATE TABLE IF NOT EXISTS shanraq_admin.workflows (
 model text PRIMARY KEY, definition jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS shanraq_admin.events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 model text NOT NULL REFERENCES shanraq_admin.workflows(model),
 record_id bigint NOT NULL, actor text NOT NULL, kind text NOT NULL,
 origin text NOT NULL, destination text NOT NULL, revision text NOT NULL,
 snapshot bytea NOT NULL, source bigint REFERENCES shanraq_admin.events(id),
 outcome text NOT NULL CHECK (outcome IN ('waiting','applied','rejected')),
 reviewer text CHECK (reviewer <> actor),
 created_at timestamptz NOT NULL DEFAULT now(), decided_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS one_request ON shanraq_admin.events(model,record_id) WHERE outcome='waiting';
CREATE INDEX IF NOT EXISTS record_events ON shanraq_admin.events(model,record_id,id DESC);
CREATE INDEX IF NOT EXISTS actor_events ON shanraq_admin.events(model,actor,id DESC);
CREATE INDEX IF NOT EXISTS decision_feed ON shanraq_admin.events(model,decided_at DESC,id DESC) WHERE reviewer IS NOT NULL;
`

func (p *Panel) installFlow(ctx context.Context, tx *sql.Tx) error {
	if p.flow == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx, flowDDL+reviewDDL); err != nil {
		return err
	}
	if p.flow.usesBackup() {
		if _, err := tx.ExecContext(ctx, backupDDL); err != nil {
			return err
		}
	}
	if p.flow.Notify {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE shanraq_admin.events ADD COLUMN IF NOT EXISTS seen_at timestamptz;
CREATE INDEX IF NOT EXISTS unread_decisions ON shanraq_admin.events(model,actor,decided_at,id)
 WHERE reviewer IS NOT NULL AND seen_at IS NULL`); err != nil {
			return err
		}
	}
	spec, err := json.Marshal(p.flow)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shanraq_admin.workflows(model,definition) VALUES($1,$2::jsonb) ON CONFLICT DO NOTHING`, p.name, string(spec))
	return err
}

// A restart without the configured workflow must not reopen unrestricted CRUD.
func (p *Panel) verifyFlow(ctx context.Context, db rowReader) error {
	var installed bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('shanraq_admin.workflows') IS NOT NULL").Scan(&installed); err != nil {
		return err
	}
	if !installed && p.flow == nil {
		return nil
	}
	if installed {
		spec, err := json.Marshal(p.flow)
		if err != nil {
			return err
		}
		var matches bool
		err = db.QueryRowContext(ctx, "SELECT definition=$2::jsonb FROM shanraq_admin.workflows WHERE model=$1", p.name, string(spec)).Scan(&matches)
		if (err == nil && matches) || (errors.Is(err, sql.ErrNoRows) && p.flow == nil) {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return errors.New("admin: workflow missing or changed, review database setup")
}

var errFlow = errors.New("admin: workflow conflict")
var errReviewer = errors.New("admin: another owner must review")

type snapshot struct {
	id             int64
	version, state string
	data           []byte
}

func (p *Panel) snapshot(ctx context.Context, tx *sql.Tx, id int64) (snapshot, error) {
	s := snapshot{id: id}
	if err := tx.QueryRowContext(ctx, `SELECT xmin::text FROM "`+p.name+`" WHERE id=$1 FOR UPDATE`, id).Scan(&s.version); err != nil {
		return s, err
	}
	data, err := p.load(ctx, tx, []int64{id})
	if err != nil {
		return s, err
	}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(data, &rows) != nil || len(rows) != 1 || string(rows[0]["id"]) != strconv.FormatInt(id, 10) || json.Unmarshal(rows[0][p.flow.Field], &s.state) != nil {
		return s, errors.New("admin: invalid workflow record")
	}
	delete(rows[0], "id")
	s.data, err = json.Marshal(rows[0])
	return s, err
}

func (p *Panel) available(ctx context.Context, tx *sql.Tx, id int64) error {
	var waiting bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM shanraq_admin.events WHERE model=$1 AND record_id=$2 AND outcome='waiting')`, p.name, id).Scan(&waiting); err != nil {
		return err
	}
	if waiting {
		return errFlow
	}
	return nil
}

func (p *Panel) recordEvent(ctx context.Context, tx *sql.Tx, s snapshot, kind, to, outcome string, source any) error {
	actor, _ := auth.Subject(ctx)
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO shanraq_admin.events(model,record_id,actor,kind,origin,destination,revision,snapshot,outcome,source)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, p.name, s.id, actor, kind, s.state, to, s.version, s.data, outcome, source).Scan(&id)
	if err != nil || kind != "move" {
		return err
	}
	if outcome == "applied" {
		return p.applied(ctx, tx, id, s.id, s.state, to)
	}
	rule, _ := p.flow.rule(s.state, to)
	if len(rule.Reviews) > 0 {
		return assign(ctx, tx, id, actor, 1, rule.Reviews[0])
	}
	return err
}

// Check the stored value after the service has decoded and normalized the input.
// A mismatch rolls back the transaction, including restores.
func (p *Panel) checkEdit(ctx context.Context, tx *sql.Tx, before snapshot) error {
	if p.flow.Reference == "" {
		return p.checkInitial(ctx, tx, before.id)
	}
	var original map[string]json.RawMessage
	var key, saved, state string
	if json.Unmarshal(before.data, &original) != nil || json.Unmarshal(original[p.flow.Reference], &key) != nil {
		return errors.New("admin: invalid reference snapshot")
	}
	if err := tx.QueryRowContext(ctx, `SELECT "`+p.flow.Reference+`","`+p.flow.Field+`" FROM "`+p.name+`" WHERE id=$1`, before.id).Scan(&saved, &state); err != nil {
		return err
	}
	if saved != key || state != p.flow.Initial {
		return errFlow
	}
	return nil
}

func (p *Panel) checkInitial(ctx context.Context, tx *sql.Tx, id int64) error {
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT "`+p.flow.Field+`" FROM "`+p.name+`" WHERE id=$1`, id).Scan(&state); err != nil {
		return err
	}
	if state != p.flow.Initial {
		return errFlow
	}
	return nil
}

type command struct {
	Action string `json:"action"`
	To     string `json:"to"`
	Event  string `json:"event"`
}

func (p *Panel) advance(w *web.Response, r *web.Request) {
	ctx := r.Context()
	i, _ := auth.Current(ctx)
	var cmd command
	if len(r.Body) > 1024 || jsonv2.Unmarshal(r.Body, &cmd, jsonv2.RejectUnknownMembers(true)) != nil {
		writeError(w, errRejected)
		return
	}
	id, ok := positiveID(r.Param)
	if !ok {
		writeError(w, errRejected)
		return
	}
	event, valid := positiveID(cmd.Event)
	switch cmd.Action {
	case "move":
		if cmd.To == "" || cmd.Event != "" {
			writeError(w, errRejected)
			return
		}
	case "approve", "reject", "restore":
		if !i.Can("team") {
			writeError(w, errReviewer)
			return
		}
		if !valid || cmd.To != "" {
			writeError(w, errRejected)
			return
		}
	default:
		writeError(w, errRejected)
		return
	}
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		// Always take the record lock first, including when two owners decide at once.
		s, err := p.snapshot(ctx, tx, id)
		if err != nil {
			return err
		}
		action := cmd.Action
		if action == "approve" || action == "reject" {
			if err := p.decide(ctx, tx, s, event, i.Username, action == "approve"); err != nil {
				return err
			}
		} else {
			if !matchesVersion(r, s.version) {
				return errStale
			}
			if err = p.available(ctx, tx, id); err != nil {
				return err
			}
			if action == "restore" {
				if err = p.restore(ctx, tx, s, event); err != nil {
					return err
				}
			} else {
				rule, ok := p.flow.rule(s.state, cmd.To)
				if !ok {
					return errFlow
				}
				outcome := "applied"
				if rule.Approval {
					action = "request"
					outcome = "waiting"
				} else if err = p.move(ctx, tx, s, rule.To); err != nil {
					return err
				}
				if err = p.recordEvent(ctx, tx, s, "move", rule.To, outcome, nil); err != nil {
					return err
				}
			}
		}
		return p.log(ctx, tx, i.Username, action, r.Param)
	})
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(204)
}

func positiveID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == raw
}

func (w *Workflow) rule(from, to string) (Transition, bool) {
	for _, rule := range w.Rules {
		if rule.From == from && rule.To == to {
			return rule, true
		}
	}
	return Transition{}, false
}

func (p *Panel) decide(ctx context.Context, tx *sql.Tx, s snapshot, event int64, user string, approve bool) error {
	var actor, from, to, version string
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT actor,origin,destination,revision,snapshot FROM shanraq_admin.events
 WHERE model=$1 AND record_id=$2 AND id=$3 AND outcome='waiting' FOR UPDATE`, p.name, s.id, event).Scan(&actor, &from, &to, &version, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return errFlow
	}
	if err != nil {
		return err
	}
	if actor == user {
		return errReviewer
	}
	rule, ok := p.flow.rule(from, to)
	if !ok || !rule.Approval {
		return errFlow
	}
	if approve && (from != s.state || version != s.version || !slices.Equal(data, s.data)) {
		return errStale
	}
	final, err := rule.review(ctx, tx, event, actor, user, data, approve)
	if err != nil || !final {
		return err
	}
	outcome := "rejected"
	if approve {
		if err = p.move(ctx, tx, s, to); err != nil {
			return err
		}
		if err = p.applied(ctx, tx, event, s.id, from, to); err != nil {
			return err
		}
		outcome = "applied"
	}
	_, err = tx.ExecContext(ctx, "UPDATE shanraq_admin.events SET outcome=$1,reviewer=$2,decided_at=now() WHERE id=$3", outcome, user, event)
	return err
}

func (p *Panel) move(ctx context.Context, tx *sql.Tx, s snapshot, to string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(s.data, &fields); err != nil {
		return err
	}
	fields[p.flow.Field], _ = json.Marshal(to)
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return p.apply(ctx, tx, s.id, body)
}

func (p *Panel) restore(ctx context.Context, tx *sql.Tx, s snapshot, event int64) error {
	if s.state != p.flow.Initial {
		return errFlow
	}
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT snapshot FROM shanraq_admin.events
 WHERE model=$1 AND record_id=$2 AND id=$3 AND kind IN ('edit','restore') AND origin=$4 AND outcome='applied'`, p.name, s.id, event, s.state).Scan(&data)
	if err != nil {
		return err
	}
	if err = p.apply(ctx, tx, s.id, data); err != nil {
		return err
	}
	if err = p.checkEdit(ctx, tx, s); err != nil {
		return err
	}
	return p.recordEvent(ctx, tx, s, "restore", s.state, "applied", event)
}

// Reuse the generated model's decoder, policy, validation and transaction.
func (p *Panel) apply(ctx context.Context, tx *sql.Tx, id int64, body []byte) error {
	actor, _ := auth.Subject(ctx)
	param := strconv.FormatInt(id, 10)
	reply := p.actions(tx, policy).Replace(ctx, shnrq.Input{Subject: actor, Method: "PUT", Param: []byte(param), Path: []byte("/records/" + param), Body: body})
	if reply.Status >= 500 {
		return errors.New("admin: workflow update failed")
	}
	if reply.Status < 200 || reply.Status >= 300 {
		return errRejected
	}
	return nil
}

// Only the team manager needs the assignment directory and task names.
// Members still see the next step on requests they submitted themselves.
func (p *Panel) visibleFlow(team bool) *Workflow {
	if team || p.flow == nil {
		return p.flow
	}
	w := *p.flow
	w.OnApplied = ""
	w.Rules = slices.Clone(w.Rules)
	for i := range w.Rules {
		w.Rules[i].Reviews = nil
	}
	return &w
}
