package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Secret holds a required text credential. Reveal it only at the point of use.
type Secret struct{ value string }

func (s Secret) Reveal() string { return s.value }

const redacted = "[REDACTED]"

func (Secret) Format(w fmt.State, _ rune)   { _, _ = io.WriteString(w, redacted) }
func (Secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LoadSecret requires exactly one of NAME or NAME_FILE. Files must be
// trusted regular files. One final LF or CRLF is removed from file input.
func LoadSecret(name string) (Secret, error) {
	if name == "" || strings.ContainsAny(name, "=\x00\r\n") {
		return Secret{}, errors.New("invalid secret name")
	}
	value, direct := os.LookupEnv(name)
	path, file := os.LookupEnv(name + "_FILE")
	if direct == file {
		return Secret{}, fmt.Errorf("set exactly one of %s and %s_FILE", name, name)
	}
	const limit = 64 << 10
	if file {
		raw, err := readFile(path, limit)
		if err != nil {
			return Secret{}, fmt.Errorf("%s_FILE: expected a readable regular file of at most 64 KiB", name)
		}
		value = string(raw)
		if line, ok := strings.CutSuffix(value, "\n"); ok {
			value = strings.TrimSuffix(line, "\r")
		}
	}
	if len(value) == 0 || len(value) > limit || strings.ContainsRune(value, 0) {
		return Secret{}, fmt.Errorf("%s: expected nonempty text of at most 64 KiB", name)
	}
	return Secret{value}, nil
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid secret file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("secret file too large")
	}
	return data, err
}
