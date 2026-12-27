package main

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

// TestInstalledModule exercises the module distribution path before a tag
// exists. A local replacement would bypass module packaging and CLI pinning.
func TestInstalledModule(t *testing.T) {
	version := os.Getenv("SHANRAQ_CHECK_VERSION")
	if version == "" {
		t.Skip("run make check-module-install from a clean checkout")
	}
	const path = "shanraq.com"
	if err := module.Check(path, version); err != nil || module.CanonicalVersion(version) != version {
		t.Fatalf("invalid candidate version %q", version)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	run := func(dir, name string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return out
	}
	rev := strings.TrimSpace(string(run(root, "git", "rev-parse", "HEAD")))
	stamp := strings.TrimSpace(string(run(root, "git", "show", "-s", "--format=%cI", rev)))
	proxy := filepath.Join(work, "proxy")
	dir := filepath.Join(proxy, path, "@v")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	info, err := json.Marshal(map[string]string{"Version": version, "Time": stamp})
	if err != nil {
		t.Fatal(err)
	}
	write("list", []byte(version+"\n"))
	write(version+".info", info)
	write(version+".mod", run(root, "git", "show", rev+":go.mod"))
	file, err := os.Create(filepath.Join(dir, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	err = zip.CreateFromVCS(file, module.Version{Path: path, Version: version}, root, rev, "")
	if closeErr := file.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}

	// Keep the synthetic module out of the developer's cache. Only the
	// ephemeral local proxy may supply it. No global Go settings change.
	t.Setenv("GOMODCACHE", filepath.Join(work, "cache"))
	t.Setenv("GOBIN", filepath.Join(work, "bin"))
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GONOSUMDB", path)
	t.Setenv("GOVCS", "*:off")
	proxyPath := filepath.ToSlash(proxy)
	if runtime.GOOS == "windows" {
		proxyPath = "/" + proxyPath
	}
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxyPath}).String())
	run(work, "go", "install", path+"/cmd/shnrq@"+version)
	t.Setenv("GOPROXY", "off")
	cli := filepath.Join(work, "bin", "shnrq")
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	var installed struct{ Version string }
	if err := json.Unmarshal(run(work, cli, "version", "-json"), &installed); err != nil || installed.Version != version {
		t.Fatalf("installed version %q, expected %q: %v", installed.Version, version, err)
	}
	for _, kind := range []string{"web", "api"} {
		run(work, cli, "new", kind, "example.org/"+kind, "--template", kind)
		app := filepath.Join(work, kind)
		run(app, cli, "resource", "books", "title:string")
		if kind == "web" {
			run(app, cli, "page", "about")
		}
		run(app, cli, "check")
		var dep struct {
			Version, Sum string
			Replace      *struct{}
		}
		if err := json.Unmarshal(run(app, "go", "list", "-m", "-json", path), &dep); err != nil {
			t.Fatal(err)
		}
		if dep.Version != version || dep.Sum == "" || dep.Replace != nil {
			t.Fatalf("%s starter did not pin %s: %+v", kind, version, dep)
		}
		t.Logf("%s starter pinned %s@%s from %s", kind, path, version, rev)
	}
}
