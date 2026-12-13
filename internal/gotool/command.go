// Package gotool runs local Go tools for the Shanraq CLI.
package gotool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Command prefers the original toolchain for local builds. A portable CLI
// built with -trimpath has no embedded GOROOT and uses tools on PATH.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if root := runtime.GOROOT(); root != "" {
		name = filepath.Join(root, "bin", name)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off")
	return cmd
}
