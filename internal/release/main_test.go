package main

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseTag(t *testing.T) {
	for _, s := range []string{"v0.1.0", "v0.1.1-alpha.1", "v1.0.0-beta.10", "v1.20.3-rc.2"} {
		if !releaseTag.MatchString(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"0.1.0", "v01.0.0", "v1.0", "v2.0.0", "v0.1.0-rc.0", "v1.0.0-rc.01", "v1.0.0/../x", "v0.1.0 -X main.foo=1"} {
		if releaseTag.MatchString(s) {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestReleaseGuards(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
	}
	run("init", "-q")
	run("commit", "--allow-empty", "-m", "first")
	run("tag", "v0.1.0")
	run("commit", "--allow-empty", "-m", "second")
	run("tag", "-a", "v0.1.1", "-m", "current")
	out := t.TempDir()
	check := func(tag, want string) {
		t.Helper()
		if err := build(tag, out, platforms); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: expected %q, got %v", tag, want, err)
		}
	}
	check("v0.1.0", "point to HEAD")
	if err := os.Mkdir(filepath.Join(out, "v0.1.1"), 0755); err != nil {
		t.Fatal(err)
	}
	check("v0.1.1", "refusing to overwrite")
	if err := os.WriteFile("uncommitted.go", nil, 0644); err != nil {
		t.Fatal(err)
	}
	check("v0.1.1", "local changes")
}

func TestKit(t *testing.T) {
	var source bytes.Buffer
	w := zip.NewWriter(&source)
	f, err := w.Create("shanraq/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("module shanraq.com")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(b *bytes.Buffer) *zip.Reader {
		z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	var kit bytes.Buffer
	if err := writeKit(&kit, read(&source), "shnrq.exe", strings.NewReader("cli")); err != nil {
		t.Fatal(err)
	}
	files := read(&kit).File
	if len(files) != 2 || files[0].Name != "shanraq/go.mod" || files[1].Name != "shanraq/bin/shnrq.exe" || files[1].Mode().Perm() != 0755 {
		t.Fatal("expected source and executable under one root")
	}
}
