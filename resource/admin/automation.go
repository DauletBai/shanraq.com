package admin

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"time"

	"shanraq.com/queue"
)

// Review is one independent approval. A nonempty Field gates this level
// on an inclusive integer threshold (minor units for money). Optional Backup
// gets an exclusive window after the deadline, before the level opens to all
// remaining eligible owners.
type Review struct {
	Owner         string `json:"owner"`
	Minutes       int    `json:"minutes"`
	Backup        string `json:"backup,omitempty"`
	BackupMinutes int    `json:"backupMinutes,omitempty"`
	Field         string `json:"field,omitempty"`
	AtLeast       int64  `json:"atLeast,omitempty,string"`
}

// Require adds ordered levels to an approval transition.
func (t Transition) Require(levels ...Review) Transition {
	t.Approval = true
	t.Reviews = slices.Clone(levels)
	return t
}

var ownerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,63}$`)

func (p *Panel) validateReviews(t Transition) error {
	if len(t.Reviews) > 8 || (!t.Approval && len(t.Reviews) > 0) {
		return errors.New("admin: expected at most eight levels on an approval")
	}
	seen := map[string]bool{}
	for i, r := range t.Reviews {
		if !ownerName.MatchString(r.Owner) || seen[r.Owner] || r.Minutes < 1 || r.Minutes > 43200 {
			return errors.New("admin: use distinct owner names and deadlines of 1 to 43200 minutes")
		}
		seen[r.Owner] = true
		if r.Backup != "" || r.BackupMinutes != 0 {
			if !ownerName.MatchString(r.Backup) || seen[r.Backup] || r.BackupMinutes < 1 || r.BackupMinutes > 43200 {
				return errors.New("admin: use a distinct backup owner and a backup window of 1 to 43200 minutes")
			}
			seen[r.Backup] = true
		}
		if r.Field == "" && r.AtLeast == 0 {
			continue
		}
		if i == 0 || !slices.ContainsFunc(p.fields, func(f Field) bool {
			return f.Name == r.Field && !f.Nullable && (f.Kind == "money" || f.Kind == "int64")
		}) {
			return errors.New("admin: require the first review unconditionally and use non-null integer thresholds")
		}
	}
	return nil
}

func (t Transition) plan(data []byte) ([]Review, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	var levels []Review
	for _, r := range t.Reviews {
		if r.Field != "" {
			value, err := strconv.ParseInt(string(fields[r.Field]), 10, 64)
			if err != nil {
				return nil, errFlow
			}
			if value < r.AtLeast {
				continue
			}
		}
		levels = append(levels, r)
	}
	return levels, nil
}

const reviewDDL = `
CREATE TABLE IF NOT EXISTS shanraq_admin.reviews (
 event_id bigint NOT NULL REFERENCES shanraq_admin.events(id),
 level integer NOT NULL CHECK(level BETWEEN 1 AND 8),
 assigned text NOT NULL,
 due_at timestamptz NOT NULL,
 reviewer text, decided_at timestamptz,
 PRIMARY KEY(event_id,level), UNIQUE(event_id,reviewer)
);
CREATE UNIQUE INDEX IF NOT EXISTS active_review ON shanraq_admin.reviews(event_id) WHERE reviewer IS NULL;
`

// Only workflows with backup routing require the extra columns. Unchanged
// installations keep working without DDL privileges or a new bootstrap.
const backupDDL = `ALTER TABLE shanraq_admin.reviews
 ADD COLUMN IF NOT EXISTS backup text,
 ADD COLUMN IF NOT EXISTS backup_until timestamptz`

func hasBackup(levels []Review) bool {
	return slices.ContainsFunc(levels, func(r Review) bool { return r.Backup != "" })
}

func (w *Workflow) usesBackup() bool {
	return slices.ContainsFunc(w.Rules, func(rule Transition) bool { return hasBackup(rule.Reviews) })
}

// Use one PostgreSQL statement time for queue order, authorization and the
// recorded decision. An empty assignment opens the level immediately.
func currentReviewer(backups bool) string {
	if !backups {
		return `CASE WHEN r.due_at>statement_timestamp() THEN r.assigned ELSE '' END`
	}
	return `CASE WHEN r.assigned='' OR r.due_at>statement_timestamp() THEN r.assigned
 WHEN r.backup_until>statement_timestamp() THEN coalesce(r.backup,'') ELSE '' END`
}

// If the intended owner submitted the request or already covered an earlier
// escalation, open the stage to the remaining independent owners immediately.
func assign(ctx context.Context, tx *sql.Tx, id int64, actor string, level int, r Review) error {
	const primary = `CASE WHEN $3::text=$4 OR EXISTS(SELECT FROM shanraq_admin.reviews WHERE event_id=$1 AND reviewer=$3)
 THEN '' ELSE $3 END`
	const due = `statement_timestamp()+$5::int * interval '1 minute'`
	args := []any{id, level, r.Owner, actor, r.Minutes}
	columns, values := "", ""
	if r.Backup != "" {
		columns = ",backup,backup_until"
		values = `,CASE WHEN $6::text=$4 OR EXISTS(SELECT FROM shanraq_admin.reviews WHERE event_id=$1 AND reviewer=$6)
 THEN NULL ELSE $6 END,` + due + `+$7::int * interval '1 minute'`
		args = append(args, r.Backup, r.BackupMinutes)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO shanraq_admin.reviews(event_id,level,assigned,due_at`+columns+`)
 VALUES($1,$2,`+primary+`,`+due+values+`)`, args...)
	return err
}

// Caller holds both record and event locks. Never trust the browser's clock,
// proposed assignee or copy of the order.
func (t Transition) review(ctx context.Context, tx *sql.Tx, id int64, actor, user string, data []byte, approve bool) (bool, error) {
	if len(t.Reviews) == 0 {
		return true, nil
	}
	levels, err := t.plan(data)
	if err != nil {
		return false, err
	}
	var n int
	var eligible bool
	var decided time.Time
	err = tx.QueryRowContext(ctx, `SELECT level,statement_timestamp(),(`+currentReviewer(hasBackup(levels))+`) IN ('',$2)
 AND NOT EXISTS(SELECT FROM shanraq_admin.reviews WHERE event_id=$1 AND reviewer=$2)
 FROM shanraq_admin.reviews r WHERE event_id=$1 AND reviewer IS NULL FOR UPDATE`, id, user).Scan(&n, &decided, &eligible)
	if err != nil {
		return false, err
	}
	if !eligible {
		return false, errReviewer
	}
	if n < 1 || n > len(levels) {
		return false, errFlow
	}
	if _, err = tx.ExecContext(ctx, `UPDATE shanraq_admin.reviews SET reviewer=$1,decided_at=$4
 WHERE event_id=$2 AND level=$3`, user, id, n, decided); err != nil {
		return false, err
	}
	if approve && n < len(levels) {
		return false, assign(ctx, tx, id, actor, n+1, levels[n])
	}
	return true, nil
}

// Change is a minimal outbound transition notice. No snapshot or account data.
type Change struct {
	Model  string `json:"model"`
	Event  string `json:"event"`
	Record string `json:"record"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (p *Panel) applied(ctx context.Context, tx *sql.Tx, event, record int64, from, to string) error {
	if p.flow.OnApplied == "" {
		return nil
	}
	for _, task := range p.tasks {
		if task.Name != p.flow.OnApplied || task.Every != 0 {
			continue
		}
		kind := p.jobKind(task.Name)
		payload := Change{p.name, strconv.FormatInt(event, 10), strconv.FormatInt(record, 10), from, to}
		ok, err := queue.Enqueue(ctx, tx, queue.Job{Kind: kind, Key: kind + ":event:" + payload.Event, Payload: payload, MaxAttempts: task.MaxAttempts})
		if err != nil {
			return err
		}
		if !ok {
			return errFlow
		}
		return nil
	}
	return errors.New("admin: missing workflow task")
}

// SignWebhook signs timestamp + "." + the exact outgoing body using HMAC-SHA256.
// Scope the secret to one workspace and destination. Sign again on every retry.
func SignWebhook(secret, body []byte, now time.Time) (stamp, signature string, err error) {
	if len(secret) < 32 || len(body) == 0 {
		return "", "", errors.New("admin: webhook needs a 32-byte or longer key and a payload")
	}
	stamp = strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return stamp, hex.EncodeToString(mac.Sum(nil)), nil
}
