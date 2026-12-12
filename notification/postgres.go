package notification

import (
	"context"
	"database/sql"
	_ "embed"
)

//go:embed sql/put.sql
var putSQL string

//go:embed sql/list.sql
var listSQL string

//go:embed sql/read.sql
var readSQL string

//go:embed sql/sent.sql
var sentSQL string

type postgresInbox struct{ db *sql.DB }

// NewPostgresInbox uses the application's pool and the notifications migration.
func NewPostgresInbox(db *sql.DB) Inbox { return postgresInbox{db} }

func (p postgresInbox) put(ctx context.Context, name, key string, item Item) (bool, error) {
	var pending bool
	err := p.db.QueryRowContext(ctx, putSQL, name, key, item.Subject, item.Text).Scan(&pending)
	return pending, err
}

func (p postgresInbox) List(ctx context.Context, name string, before int64) (Page, error) {
	rows, err := p.db.QueryContext(ctx, listSQL, name, before)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		var v Item
		if err = rows.Scan(&v.ID, &v.Subject, &v.Text, &v.Created, &v.Read); err != nil {
			return Page{}, err
		}
		items = append(items, v)
	}
	return page(items), rows.Err()
}

func (p postgresInbox) update(ctx context.Context, query, name string, arg any) error {
	result, err := p.db.ExecContext(ctx, query, name, arg)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (p postgresInbox) MarkRead(ctx context.Context, name string, id int64) error {
	return p.update(ctx, readSQL, name, id)
}

func (p postgresInbox) sent(ctx context.Context, name, key string) error {
	return p.update(ctx, sentSQL, name, key)
}
