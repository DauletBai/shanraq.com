package distributed

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"time"

	"shanraq.com/postgres"
	"shanraq.com/realtime"
)

var ErrGap = errors.New("distributed: missing outbox event")

// notificationChannel returns a safe, fixed-length LISTEN identifier.
func notificationChannel(topic string) string {
	sum := sha256.Sum256([]byte(topic))
	return "shanraq_" + hex.EncodeToString(sum[:16])
}

// Publish appends a JSON event in the caller's transaction. Updating one
// stream row serializes writers until commit. A sequence allocated by
// nextval alone could let a later commit hide an earlier, uncommitted row.
func Publish(ctx context.Context, tx *sql.Tx, topic string, value any) (int64, error) {
	if tx == nil || !name.MatchString(topic) {
		return 0, ErrInvalid
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	var seq int64
	var notification any
	err = tx.QueryRowContext(ctx, `WITH advanced AS (
 INSERT INTO shanraq.event_streams AS stream(topic,head) VALUES ($1,1)
 ON CONFLICT (topic) DO UPDATE SET head=stream.head+1
 RETURNING topic,head
 ), appended AS (
 INSERT INTO shanraq.outbox(topic,seq,payload)
 SELECT topic,head,$2::jsonb FROM advanced RETURNING seq
 )
 SELECT seq,pg_notify($3,'') FROM appended`, topic, string(payload), notificationChannel(topic)).Scan(&seq, &notification)
	return seq, err
}

type Start int

const (
	// Earliest starts at the first retained event.
	Earliest Start = iota
	// Latest starts after the most recent committed event.
	Latest
)

// Subscription tracks a durable cursor for one named consumer group.
// Separate groups receive independent copies. Replicas sharing a group
// take turns handling that group's events.
type Subscription struct {
	db           *sql.DB
	topic, group string
}

// Subscribe only uses start when the group is created. Restarting a group
// always resumes its committed position.
func Subscribe(ctx context.Context, db *sql.DB, topic, group string, start Start) (*Subscription, error) {
	if db == nil || !name.MatchString(topic) || !name.MatchString(group) || start != Earliest && start != Latest {
		return nil, ErrInvalid
	}
	err := postgres.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO shanraq.event_streams(topic) VALUES ($1)
 ON CONFLICT DO NOTHING`, topic); err != nil {
			return err
		}
		// Serialize creation with pruning and publishing.
		_, err := tx.ExecContext(ctx, `INSERT INTO shanraq.event_consumers(topic,consumer,ack)
 SELECT topic,$2,CASE WHEN $3 THEN head ELSE floor_seq END
 FROM shanraq.event_streams WHERE topic=$1 FOR UPDATE
 ON CONFLICT DO NOTHING`, topic, group, start == Latest)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &Subscription{db, topic, group}, nil
}

// Event is uniquely identified by (Topic, Sequence) across retries.
type Event struct {
	Topic     string         `json:"topic"`
	Sequence  int64          `json:"sequence,string"`
	Payload   jsontext.Value `json:"payload"`
	CreatedAt time.Time      `json:"created_at"`
}

type Handler func(context.Context, *sql.Tx, Event) error

// Next handles at most one event. Keep the callback short. Its database
// writes and cursor advance commit together. External effects may repeat.
func (s *Subscription) Next(ctx context.Context, handle Handler) (bool, error) {
	if s == nil || s.db == nil || handle == nil {
		return false, ErrInvalid
	}
	var handled bool
	err := postgres.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var ack int64
		if err := tx.QueryRowContext(ctx, `SELECT ack FROM shanraq.event_consumers
 WHERE topic=$1 AND consumer=$2 FOR UPDATE`, s.topic, s.group).Scan(&ack); err != nil {
			return err
		}
		e := Event{Topic: s.topic}
		var payload []byte
		// Read the head and expected row in a single snapshot. A missing
		// final event must be reported even if no later publication arrives.
		var created sql.NullTime
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(o.seq,0),o.payload,o.created_at
 FROM shanraq.event_streams AS s
 LEFT JOIN shanraq.outbox AS o ON o.topic=s.topic AND o.seq=$2::bigint+1
 WHERE s.topic=$1 AND s.head>$2`, s.topic, ack).Scan(&e.Sequence, &payload, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if e.Sequence != ack+1 {
			return ErrGap
		}
		e.CreatedAt = created.Time
		e.Payload = payload
		if err := handle(ctx, tx, e); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE shanraq.event_consumers
 SET ack=$3,updated_at=clock_timestamp() WHERE topic=$1 AND consumer=$2`, s.topic, s.group, e.Sequence)
		handled = err == nil
		return err
	})
	return handled && err == nil, err
}

// Forward broadcasts the full durable event through a local SSE/WebSocket
// channel. Clients can deduplicate by topic and sequence across reconnects.
func Forward(channel *realtime.Channel) Handler {
	return func(_ context.Context, _ *sql.Tx, e Event) error {
		if channel == nil {
			return ErrInvalid
		}
		return channel.Publish(e)
	}
}

// Lag returns the number of committed events this group has yet to handle.
func (s *Subscription) Lag(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrInvalid
	}
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT head-ack FROM shanraq.event_streams
 JOIN shanraq.event_consumers USING(topic) WHERE topic=$1 AND consumer=$2`, s.topic, s.group).Scan(&n)
	return n, err
}

// Prune removes a bounded prefix acknowledged by every group while
// retaining at least keep recent events. A topic without groups is untouched.
func Prune(ctx context.Context, db *sql.DB, topic string, keep int64, limit int) (int64, error) {
	if db == nil || !name.MatchString(topic) || keep < 0 || limit < 1 || limit > 10000 {
		return 0, ErrInvalid
	}
	var count int64
	err := postgres.Transaction(ctx, db, func(tx *sql.Tx) error {
		var head, floor, ack int64
		if err := tx.QueryRowContext(ctx, `SELECT head,floor_seq FROM shanraq.event_streams
 WHERE topic=$1 FOR UPDATE`, topic).Scan(&head, &floor); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(min(ack),0) FROM shanraq.event_consumers
 WHERE topic=$1`, topic).Scan(&ack); err != nil {
			return err
		}
		count = min(min(ack, head-keep)-floor, int64(limit))
		if count <= 0 {
			count = 0
			return nil
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM shanraq.outbox WHERE topic=$1 AND seq<=$2`, topic, floor+count)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != count {
			return ErrGap
		}
		_, err = tx.ExecContext(ctx, `UPDATE shanraq.event_streams SET floor_seq=$2 WHERE topic=$1`, topic, floor+count)
		return err
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
