// Package dev implements local development commands for trusted Shanraq modules.
package dev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"shanraq.com/config"
	"shanraq.com/internal/scaffold"
)

func tool(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", name), args...)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off")
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	return cmd
}

func target(ctx context.Context) (string, error) {
	if _, err := os.Stat("go.mod"); err != nil {
		return "", errors.New("run from the root of a Shanraq module containing go.mod")
	}
	cmd := tool(ctx, "go", "list", "-mod=readonly", "-m", "-f", "{{.Path}}")
	cmd.Stdout = nil
	module, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("cannot load go.mod with %s: %w", runtime.Version(), err)
	}
	if strings.TrimSpace(string(module)) == "shanraq.com" {
		return "./cmd/site", nil
	}
	if _, err := os.Stat("routes_gen.go"); err != nil {
		return "", errors.New("expected routes_gen.go in the generated application root")
	}
	return ".", nil
}

// Run executes one CLI command. The project and its tests run with the
// developer's permissions and environment.
func Run(ctx context.Context, command, addr string) error {
	pkg, err := target(ctx)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "shnrq-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if command == "dev" {
		return watch(ctx, pkg, dir, addr)
	}
	binary := filepath.Join(dir, "app.exe")
	if command == "routes" || command == "openapi" {
		if err := build(ctx, pkg, binary); err != nil {
			return err
		}
		return inspect(ctx, binary, "-"+command)
	}
	fmt.Println("Toolchain", runtime.Version(), "·", pkg)
	var problems []error
	check := func(name string, err error) {
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", name, err))
			return
		}
		fmt.Println("ok  ", name)
	}
	_, err = config.LoadHTTP()
	check("HTTP configuration", err)
	if pkg == "." {
		check("Generated routes", scaffold.CheckWire())
	}
	if err := build(ctx, pkg, binary); err != nil {
		check("Build", err)
	} else if len(problems) == 0 {
		check("Application startup checks", inspect(ctx, binary, "-check"))
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	if command == "doctor" {
		return nil
	}
	if err := formatting(ctx); err != nil {
		return err
	}
	for _, step := range []string{"vet", "test"} {
		if err := tool(ctx, "go", step, "-mod=readonly", "./...").Run(); err != nil {
			return fmt.Errorf("go %s: %w", step, err)
		}
		fmt.Println("ok  ", "go "+step)
	}
	return nil
}

func build(ctx context.Context, pkg, binary string) error {
	return tool(ctx, "go", "build", "-mod=readonly", "-o", binary, pkg).Run()
}

func inspect(ctx context.Context, binary, flag string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, flag)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("application %s failed (check the starter version and startup diagnostics): %w", flag, err)
	}
	return nil
}

func walk(fn func(string, fs.DirEntry) error) error {
	return filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if strings.HasPrefix(name, ".") || name == "bin" || name == "node_modules" || name == "vendor" || name == "secrets" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !entry.Type().IsRegular() {
			return nil
		}
		return fn(path, entry)
	})
}

func formatting(ctx context.Context) error {
	var paths []string
	if err := walk(func(path string, _ fs.DirEntry) error {
		if strings.HasSuffix(path, ".go") {
			paths = append(paths, "."+string(filepath.Separator)+path)
		}
		return nil
	}); err != nil {
		return err
	}
	var output bytes.Buffer
	for len(paths) > 0 {
		n := min(len(paths), 100)
		cmd := tool(ctx, "gofmt", append([]string{"-l"}, paths[:n]...)...)
		cmd.Stdout = &output
		if err := cmd.Run(); err != nil {
			return err
		}
		paths = paths[n:]
	}
	if output.Len() > 0 {
		return fmt.Errorf("run gofmt on the following files:\n%s", output.String())
	}
	fmt.Println("ok   gofmt")
	return nil
}
