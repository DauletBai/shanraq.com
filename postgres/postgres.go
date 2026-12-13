// Package postgres builds transactional PostgreSQL migrations and data seeds.
package postgres

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

//go:embed migrations/000000_runtime.up.sql
var RuntimeSQL string

//go:embed migrations/000000_runtime_distributed.up.sql
var DistributedSQL string

//go:embed migrations/000000_runtime_cache.up.sql
var CacheSQL string

//go:embed migrations/000000_runtime_ratelimit.up.sql
var RateLimitSQL string

//go:embed migrations/000000_sessions.up.sql
var SessionsSQL string

//go:embed migrations/000000_sessions_security.up.sql
var SecuritySQL string

//go:embed migrations/000000_user_notifications.up.sql
var NotificationsSQL string

//go:embed migrations/000000_user_storage.up.sql
var StorageSQL string

var validName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*([.]up)?[.]sql$`)

// Script returns one PostgreSQL statement for use with DB.ExecContext or psql.
// Only trusted, transaction-compatible SQL belongs in these directories.
func Script(files fs.FS, dir string) (string, error) {
	suffix := ".sql"
	switch dir {
	case "migrations":
		suffix = ".up.sql"
	case "seeds":
	default:
		return "", fmt.Errorf("postgres: unknown directory %q", dir)
	}
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`DO $shanraq$
BEGIN
  PERFORM pg_advisory_xact_lock(729408561956);
  CREATE SCHEMA IF NOT EXISTS shanraq;
  CREATE TABLE IF NOT EXISTS shanraq.applied (
    path text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now()
  );
`)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, suffix) {
			continue
		}
		if !validName.MatchString(name) || entry.Type()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("postgres: invalid file %q", name)
		}
		path := dir + "/" + name
		sql, err := fs.ReadFile(files, path)
		if err != nil {
			return "", err
		}
		body := string(sql)
		if strings.Contains(body, "$shanraq$") || strings.Contains(body, "$statement$") || strings.TrimSpace(body) == "" {
			return "", fmt.Errorf("postgres: empty script or reserved delimiter in %s", path)
		}
		fmt.Fprintf(&b, `  IF EXISTS (SELECT FROM shanraq.applied WHERE path='%[1]s' AND checksum<>'%[2]x') THEN
    RAISE EXCEPTION 'Modified file: %[1]s';
  ELSIF NOT EXISTS (SELECT FROM shanraq.applied WHERE path='%[1]s') THEN
    EXECUTE $statement$%[3]s$statement$;
    INSERT INTO shanraq.applied(path,checksum) VALUES ('%[1]s','%[2]x');
  END IF;
`, path, sha256.Sum256(sql), body)
	}
	b.WriteString("END;\n$shanraq$;\n")
	return b.String(), nil
}
