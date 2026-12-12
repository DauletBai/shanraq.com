package scaffold

import (
	"errors"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
)

// Notification creates a standalone, editable Go package with embedded translations.
func Notification(name string) error {
	if !identifier.MatchString(name) || len(name) > 63 || !token.IsIdentifier(name) || name == "main" || name == "vendor" || name == "init" || name == "testdata" {
		return fmt.Errorf("invalid notification name %q", name)
	}
	for _, file := range []string{"go.mod", wiring} {
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("run notification from the generated application root")
		}
	}
	dir := filepath.Join("internal", "notifications", name)
	output := map[string][]byte{}
	for _, file := range []string{"notification.go", "notification_test.go"} {
		b, err := render(file, name)
		if err != nil {
			return err
		}
		output[filepath.Join(dir, file)] = b
	}
	for _, lang := range []struct{ Tag, Subject, Hello string }{
		{"en", "New notification", "Hello"},
		{"kk", "Жаңа хабарлама", "Сәлем"},
		{"ru", "Новое уведомление", "Здравствуйте"},
	} {
		for _, ext := range []string{".txt", ".html"} {
			b, err := render("message"+ext, lang)
			if err != nil {
				return err
			}
			output[filepath.Join(dir, lang.Tag+ext)] = b
		}
	}
	for _, parent := range []string{"internal", filepath.Dir(dir)} {
		if err := os.Mkdir(parent, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
			return fmt.Errorf("expected directory %s", parent)
		}
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	if err := writeNew(output); err != nil {
		_ = os.Remove(dir)
		return err
	}
	return nil
}
