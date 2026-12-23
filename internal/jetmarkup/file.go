package jetmarkup

import (
	"fmt"
	"io"
	"io/fs"

	"shanraq.com/internal/jethttp"
)

// ReadSource bounds a single trusted layout, page or partial before parsing.
func ReadSource(files fs.FS, path string) (string, error) {
	f, err := files.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, jethttp.MaxBody+1))
	if err != nil {
		return "", err
	}
	if len(data) > jethttp.MaxBody {
		return "", fmt.Errorf("jettmpl: %s exceeds 64 KiB", path)
	}
	return string(data), nil
}
