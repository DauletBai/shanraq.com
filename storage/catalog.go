package storage

import (
	"cmp"
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"slices"
	"sync"
)

type record struct {
	File
	owner string
	seq   int64
}

// Catalog tracks ownership independently from the object backend.
type Catalog interface {
	add(context.Context, string, File) error
	find(context.Context, string) (record, error)
	list(context.Context, string, int64) ([]record, error)
	drop(context.Context, string, string) error
}

type Page struct {
	Items []File `json:"items"`
	Next  int64  `json:"next,string,omitzero"`
}

// List returns at most 20 files for one owner, newest first. Start with before=0.
func (s *Store) List(ctx context.Context, owner string, before int64) (Page, error) {
	records, err := s.catalog.list(ctx, owner, before)
	if err != nil {
		return Page{}, err
	}
	var p Page
	if len(records) > pageSize {
		records = records[:pageSize]
		p.Next = records[pageSize-1].seq
	}
	for _, r := range records {
		p.Items = append(p.Items, r.File)
	}
	return p, nil
}

type memoryCatalog struct {
	mu    sync.Mutex
	seq   int64
	files map[string]record
}

// NewMemoryCatalog is for temporary files and tests. It does not survive a restart.
func NewMemoryCatalog() Catalog { return &memoryCatalog{files: make(map[string]record)} }

func (m *memoryCatalog) add(_ context.Context, owner string, f File) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files[f.ID]; ok {
		return errors.New("storage: duplicate ID")
	}
	m.seq++
	m.files[f.ID] = record{f, owner, m.seq}
	return nil
}

func (m *memoryCatalog) find(_ context.Context, id string) (record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.files[id]
	if !ok {
		return record{}, ErrNotFound
	}
	return r, nil
}

func (m *memoryCatalog) list(_ context.Context, owner string, before int64) ([]record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []record
	for _, r := range m.files {
		if r.owner == owner && (before == 0 || r.seq < before) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b record) int { return cmp.Compare(b.seq, a.seq) })
	return out, nil
}

func (m *memoryCatalog) drop(_ context.Context, owner, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.files[id].owner != owner {
		return ErrNotFound
	}
	delete(m.files, id)
	return nil
}

//go:embed sql/add.sql
var addSQL string

//go:embed sql/find.sql
var findSQL string

//go:embed sql/list.sql
var listSQL string

//go:embed sql/drop.sql
var dropSQL string

type postgresCatalog struct{ db *sql.DB }

// NewPostgresCatalog uses the application pool and the user storage migration.
func NewPostgresCatalog(db *sql.DB) Catalog {
	if db == nil {
		return nil
	}
	return postgresCatalog{db}
}

func (p postgresCatalog) add(ctx context.Context, owner string, f File) error {
	_, err := p.db.ExecContext(ctx, addSQL, f.ID, owner, f.Name, f.Type, f.Size, f.Public, f.Width, f.Height, f.Created)
	return err
}

func scan(row interface{ Scan(...any) error }) (record, error) {
	var r record
	err := row.Scan(&r.seq, &r.ID, &r.owner, &r.Name, &r.Type, &r.Size, &r.Public, &r.Width, &r.Height, &r.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, ErrNotFound
	}
	return r, err
}

func (p postgresCatalog) find(ctx context.Context, id string) (record, error) {
	return scan(p.db.QueryRowContext(ctx, findSQL, id))
}

func (p postgresCatalog) list(ctx context.Context, owner string, before int64) ([]record, error) {
	rows, err := p.db.QueryContext(ctx, listSQL, owner, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []record
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p postgresCatalog) drop(ctx context.Context, owner, id string) error {
	_, err := p.db.ExecContext(ctx, dropSQL, owner, id)
	return err
}
