// Package storage manages bounded uploads, private downloads and expiring links.
package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("storage: file not found")
	ErrTooLarge = errors.New("storage: file exceeds size limit")
	ErrName     = errors.New("storage: invalid filename")
	ErrType     = errors.New("storage: unsupported or invalid file")
	ErrPixels   = errors.New("storage: image exceeds pixel limit")
)

const (
	maxBytes  = 64 << 20
	maxPixels = 16_000_000
	pageSize  = 20
)

var types = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".pdf": "application/pdf", ".txt": "text/plain",
}

// File is safe to return to the owner. The client filename is never a storage path.
type File struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Size    int64     `json:"size"`
	Public  bool      `json:"public"`
	Width   int       `json:"width,omitzero"`
	Height  int       `json:"height,omitzero"`
	Created time.Time `json:"created_at"`
}

func (f File) key() string {
	if f.Public {
		return "public/" + f.ID
	}
	return "private/" + f.ID
}

// Backend holds unmodified file bytes. Use NewLocal.
type Backend interface {
	put(context.Context, string, string, []byte) error
	get(context.Context, string, int64) ([]byte, error)
	remove(context.Context, string) error
}

// Options limits each upload. AllowedTypes can narrow the built-in MIME list.
// SigningKey must contain 32 random bytes to enable temporary downloads.
type Options struct {
	MaxBytes     int64
	MaxPixels    int
	AllowedTypes []string
	SigningKey   []byte
	LinkTTL      time.Duration
}

type Store struct {
	backend Backend
	catalog Catalog
	options Options
	allowed map[string]bool
	now     func() time.Time
}

// New constructs a store. Defaults are 8 MiB, 12 megapixels and five-minute links.
func New(backend Backend, catalog Catalog, options Options) (*Store, error) {
	if backend == nil || catalog == nil {
		return nil, errors.New("storage: backend and catalog required")
	}
	if options.MaxBytes == 0 {
		options.MaxBytes = 8 << 20
	}
	if options.MaxPixels == 0 {
		options.MaxPixels = 12_000_000
	}
	if options.LinkTTL == 0 {
		options.LinkTTL = 5 * time.Minute
	}
	if options.MaxBytes < 1 || options.MaxBytes > maxBytes || options.MaxPixels < 1 || options.MaxPixels > maxPixels || options.LinkTTL < time.Second || options.LinkTTL > 24*time.Hour {
		return nil, errors.New("storage: invalid limits")
	}
	if options.SigningKey != nil && (len(options.SigningKey) != 32 || bytes.Equal(options.SigningKey, make([]byte, 32))) {
		return nil, errors.New("storage: provide 32 random signing key bytes")
	}
	options.SigningKey = bytes.Clone(options.SigningKey)
	all := map[string]bool{}
	for _, typ := range types {
		all[typ] = true
	}
	allowed := all
	if options.AllowedTypes != nil {
		allowed = map[string]bool{}
		for _, typ := range options.AllowedTypes {
			if !all[typ] {
				return nil, fmt.Errorf("storage: unsupported MIME type %q", typ)
			}
			allowed[typ] = true
		}
		if len(allowed) == 0 {
			return nil, errors.New("storage: empty allowlist")
		}
	}
	return &Store{backend: backend, catalog: catalog, options: options, allowed: allowed, now: time.Now}, nil
}

func readBounded(src io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(src, limit+1))
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, err
}

func (s *Store) validate(name string, b []byte) (File, error) {
	if !utf8.ValidString(name) || len(name) > 200 || name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\:") || strings.HasPrefix(name, ".") || strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return File{}, ErrName
	}
	typ := types[strings.ToLower(path.Ext(name))]
	detected := "text/plain"
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")):
		detected = "application/pdf"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		detected = "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		detected = "image/jpeg"
	case bytes.HasPrefix(bytes.TrimSpace(b), []byte("<")):
		return File{}, ErrType
	}
	if len(b) == 0 || !s.allowed[typ] || typ != detected {
		return File{}, ErrType
	}
	f := File{Name: name, Type: typ, Size: int64(len(b))}
	switch typ {
	case "image/png", "image/jpeg":
		img, err := decodeImage(b, s.options.MaxPixels)
		if err != nil {
			return File{}, err
		}
		f.Width, f.Height = img.Bounds().Dx(), img.Bounds().Dy()
	case "text/plain":
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return File{}, ErrType
		}
	case "application/pdf":
		if !bytes.HasSuffix(bytes.TrimSpace(b), []byte("%%EOF")) {
			return File{}, ErrType
		}
	}
	return f, nil
}

// Upload stores an immutable file. The caller supplies a trusted account identifier.
func (s *Store) Upload(ctx context.Context, owner, name string, src io.Reader, public bool) (File, error) {
	if owner == "" || src == nil {
		return File{}, errors.New("storage: owner and reader required")
	}
	b, err := readBounded(src, s.options.MaxBytes)
	if err != nil {
		return File{}, err
	}
	return s.save(ctx, owner, name, b, public)
}

func (s *Store) save(ctx context.Context, owner, name string, data []byte, public bool) (File, error) {
	f, err := s.validate(name, data)
	if err != nil {
		return File{}, err
	}
	var id [16]byte
	rand.Read(id[:])
	f.ID = hex.EncodeToString(id[:])
	f.Public = public
	f.Created = s.now().UTC()
	if err = s.backend.put(ctx, f.key(), f.Type, data); err != nil {
		return File{}, err
	}
	if err = s.catalog.add(ctx, owner, f); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return File{}, errors.Join(err, s.backend.remove(cleanup, f.key()))
	}
	return f, nil
}

func (s *Store) lookup(ctx context.Context, id string) (record, error) {
	if len(id) != 32 {
		return record{}, ErrNotFound
	}
	if _, err := hex.DecodeString(id); err != nil {
		return record{}, ErrNotFound
	}
	return s.catalog.find(ctx, id)
}

func (s *Store) owned(ctx context.Context, owner, id string) (File, error) {
	r, err := s.lookup(ctx, id)
	if err != nil {
		return File{}, err
	}
	if owner == "" || owner != r.owner {
		return File{}, ErrNotFound
	}
	return r.File, nil
}

func (s *Store) load(ctx context.Context, f File) ([]byte, error) {
	if f.Size < 1 || f.Size > maxBytes {
		return nil, ErrTooLarge
	}
	b, err := s.backend.get(ctx, f.key(), f.Size)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != f.Size {
		return nil, errors.New("storage: inconsistent file size")
	}
	return b, nil
}

// Download checks ownership before reading any bytes.
func (s *Store) Download(ctx context.Context, owner, id string) (File, []byte, error) {
	f, err := s.owned(ctx, owner, id)
	if err != nil {
		return File{}, nil, err
	}
	b, err := s.load(ctx, f)
	return f, b, err
}

// Delete removes the bytes first. Missing bytes are safe to delete again.
func (s *Store) Delete(ctx context.Context, owner, id string) error {
	f, err := s.owned(ctx, owner, id)
	if err != nil {
		return err
	}
	if err = s.backend.remove(ctx, f.key()); err != nil {
		return err
	}
	return s.catalog.drop(ctx, owner, id)
}
