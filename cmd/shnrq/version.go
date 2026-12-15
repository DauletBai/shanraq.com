package main

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
)

// Release builds set both values from the same Git snapshot.
var version = "dev"
var revision string

// Only a CLI installed from a checksummed Go module should pin new apps.
// Kits and source builds keep their existing offline checkout workflow.
func installedVersion() string {
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Path == "shanraq.com" && b.Main.Sum != "" && b.Main.Replace == nil {
		return b.Main.Version
	}
	return ""
}

type buildInfo struct {
	Version  string `json:"version"`
	Revision string `json:"revision"`
	Modified bool   `json:"modified"`
	Go       string `json:"go"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
}

func printVersion(w io.Writer, asJSON bool) error {
	info := buildInfo{Version: version, Revision: revision, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if v := installedVersion(); v != "" {
		info.Version = v
	}
	if info.Revision == "" {
		if build, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range build.Settings {
				switch setting.Key {
				case "vcs.revision":
					info.Revision = setting.Value
				case "vcs.modified":
					info.Modified = setting.Value == "true"
				}
			}
		}
	}
	if asJSON {
		return json.NewEncoder(w).Encode(info)
	}
	commit := info.Revision
	if commit == "" {
		commit = "unknown"
	}
	if info.Modified {
		commit += "+modified"
	}
	_, err := fmt.Fprintf(w, "shnrq %s (%s, %s, %s/%s)\n", info.Version, commit, info.Go, info.OS, info.Arch)
	return err
}
