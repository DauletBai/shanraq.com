// Command release builds offline Shanraq kits from a single Git commit.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"shanraq.com/internal/gotool"
)

type manifest struct {
	Version string   `json:"version"`
	Commit  string   `json:"commit"`
	Go      string   `json:"go"`
	Targets []string `json:"targets"`
}

var platforms = []string{
	"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64",
}

// A release tag must be safe as a filename and as a linker argument.
// The current module path supports major versions zero and one.
var releaseTag = regexp.MustCompile(`^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.[1-9][0-9]*)?$`)

func main() {
	host := flag.Bool("host", false, "package only the current platform")
	out := flag.String("out", "bin/releases", "parent directory for versioned output")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	targets := platforms
	if *host {
		targets = []string{runtime.GOOS + "/" + runtime.GOARCH}
	}
	if err := build(os.Getenv("RELEASE_VERSION"), *out, targets); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func build(version, out string, targets []string) error {
	if version != "" && !releaseTag.MatchString(version) {
		return fmt.Errorf("invalid release tag %q", version)
	}
	head, err := git("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	commit := strings.TrimSpace(string(head))
	if version == "" {
		version = "dev-" + commit[:12]
	} else {
		tag, err := git("rev-parse", "--verify", "refs/tags/"+version+"^{commit}")
		if err != nil || !bytes.Equal(tag, head) {
			return errors.New("release tag must exist and point to HEAD")
		}
	}
	status, err := git("status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return err
	}
	if len(status) != 0 {
		return errors.New("commit or set aside local changes before packaging")
	}

	dest := filepath.Join(out, version)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("refusing to overwrite %s", dest)
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(out, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	work, err := os.MkdirTemp("", "shanraq-src-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	// Use exactly the same tracked files for compilation and distribution.
	snapshot, err := git("-c", "core.autocrlf=false", "archive", "--format=zip", "--prefix=shanraq/", commit)
	if err != nil {
		return err
	}
	src, err := zip.NewReader(bytes.NewReader(snapshot), int64(len(snapshot)))
	if err != nil {
		return err
	}
	if err := os.CopyFS(work, src); err != nil {
		return err
	}
	root := filepath.Join(work, "shanraq")
	meta := manifest{version, commit, runtime.Version(), targets}
	var sums bytes.Buffer
	for _, target := range targets {
		name := "shanraq-" + version + "-" + strings.ReplaceAll(target, "/", "-") + ".zip"
		fmt.Println("Building", name)
		if err := kit(root, src, meta, target, filepath.Join(stage, name), &sums); err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	fmt.Fprintf(&sums, "%x  manifest.json\n", sha256.Sum256(data))
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), data, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "SHA256SUMS"), sums.Bytes(), 0644); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	fmt.Println("Built", dest)
	return nil
}

func kit(root string, src *zip.Reader, meta manifest, target, dest string, sums io.Writer) error {
	system, arch, _ := strings.Cut(target, "/")
	name := "shnrq"
	if system == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(filepath.Dir(root), name)
	flags := "-X main.version=" + meta.Version + " -X main.revision=" + meta.Commit
	cmd := gotool.Command(context.Background(), "go", "build", "-trimpath", "-buildvcs=false",
		"-mod=readonly", "-ldflags", flags, "-o", binary, "./cmd/shnrq")
	cmd.Dir = root
	cmd.Env = append(cmd.Env, "GOENV=off", "GOFLAGS=", "GOEXPERIMENT=", "CGO_ENABLED=0",
		"GOOS="+system, "GOARCH="+arch, "GOAMD64=v1", "GOARM64=v8.0")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	// Validate cross-compiled binaries without executing foreign code.
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return err
	}
	settings := make(map[string]string)
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if info.Path != "shanraq.com/cmd/shnrq" || info.GoVersion != meta.Go ||
		settings["GOOS"] != system || settings["GOARCH"] != arch || settings["CGO_ENABLED"] != "0" {
		return fmt.Errorf("unexpected build metadata for %s", name)
	}
	exe, err := os.Open(binary)
	if err != nil {
		return err
	}
	defer exe.Close()
	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	hash := sha256.New()
	err = writeKit(io.MultiWriter(file, hash), src, name, exe)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(sums, "%x  %s\n", hash.Sum(nil), filepath.Base(dest))
	return err
}

func writeKit(w io.Writer, src *zip.Reader, name string, exe io.Reader) error {
	z := zip.NewWriter(w)
	for _, entry := range src.File {
		if err := z.Copy(entry); err != nil {
			return err
		}
	}
	header := &zip.FileHeader{Name: "shanraq/bin/" + name, Method: zip.Deflate}
	header.SetMode(0755)
	header.Modified = src.File[0].Modified.UTC()
	dst, err := z.CreateHeader(header)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, exe); err != nil {
		return err
	}
	return z.Close()
}
