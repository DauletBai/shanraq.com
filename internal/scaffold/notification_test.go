package scaffold

import (
	"os"
	"strings"
	"testing"

	"shanraq.com/mail"
)

func TestNativeNotification(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"go.mod", wiring} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Notification("welcome"); err != nil {
		t.Fatal(err)
	}
	files := os.DirFS("internal/notifications/welcome")
	type data struct{ Name, Detail string }
	native, err := mail.ParseNative[data](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	standard, err := mail.Parse[data](files, "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "kk-KZ", "ru", "fr"} {
		v := data{"Абай", "<Go> & Rust"}
		got, err := native.Render(lang, v)
		want, refErr := standard.Render(lang, v)
		if err != nil || refErr != nil || got != want || !strings.Contains(got.HTML, "&lt;Go&gt; &amp; Rust") {
			t.Errorf("%s: %+v (%v), want %+v (%v)", lang, got, err, want, refErr)
		}
	}
}
