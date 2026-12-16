package dev

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/internal/childlog"
)

type stamp struct {
	size     int64
	modified time.Time
}

func snapshot() (map[string]stamp, error) {
	files := make(map[string]stamp)
	err := walk(func(path string, d fs.DirEntry) error {
		switch filepath.Ext(path) {
		case ".go", ".mod", ".sum", ".html", ".css", ".js", ".tmpl", ".sql", ".txt", ".json", ".svg":
		default:
			if !strings.HasPrefix(filepath.ToSlash(path), "public/") {
				return nil
			}
		}
		info, err := d.Info()
		if err == nil {
			files[path] = stamp{info.Size(), info.ModTime()}
		}
		return err
	})
	return files, err
}

func watch(ctx context.Context, pkg, dir, addr string) error {
	cfg, err := config.LoadHTTP()
	if err != nil {
		return err
	}
	if cfg.Production {
		return errors.New("shnrq dev requires APP_ENV=development")
	}
	if addr == "" {
		addr = cfg.Addr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return errors.New("shnrq dev requires a loopback address such as 127.0.0.1:8080")
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer ln.Close()
	tcp := ln.Addr().(*net.TCPAddr)
	hosts := []string{tcp.String(), fmt.Sprintf("localhost:%d", tcp.Port)}
	if tcp.Port == 80 {
		hosts = append(hosts, "localhost", strings.TrimSuffix(tcp.String(), ":80"))
	}
	front := new(preview)
	server := shanraq.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(hosts, strings.ToLower(r.Host)) {
			http.Error(w, "invalid host", http.StatusMisdirectedRequest)
			return
		}
		front.ServeHTTP(w, r)
	}))
	defer server.Close()
	fail := make(chan error, 1)
	go func() { fail <- server.Serve(ln) }()
	fmt.Printf("Shanraq dev · http://%s · Ctrl+C to stop\n", tcp)
	var active *process
	defer func() {
		front.replace(0, nil, "", "")
		if active != nil {
			active.stop()
		}
	}()
	var exited <-chan struct{}
	var seen map[string]stamp
	var pending bool
	var generation int
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		files, err := snapshot()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// An editor replaced a file during the walk. Retry next tick.
		case err != nil:
			return err
		case seen != nil && !maps.Equal(seen, files):
			seen, pending = files, true
		case seen == nil || pending:
			seen, pending = files, false
			generation++
			fmt.Println("Building", pkg)
			path := filepath.Join(dir, fmt.Sprintf("app-%d.exe", generation))
			var diagnostic location
			next, err := launch(ctx, pkg, path, &diagnostic)
			if ctx.Err() != nil {
				if next != nil {
					next.stop()
				}
				return nil
			}
			if err != nil {
				os.Remove(path)
				fmt.Fprintln(os.Stderr, err)
				front.replace(generation, active, "Build or startup failed", string(diagnostic))
			} else {
				front.replace(generation, next, "", "")
				if active != nil {
					active.stop()
				}
				active, exited = next, next.done
				fmt.Println("Ready ·", generation)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-fail:
			return err
		case <-exited:
			fmt.Fprintln(os.Stderr, "Application exited. Save a file to retry.")
			active.stop()
			active, exited = nil, nil
			generation++
			front.replace(generation, nil, "Application stopped", "")
		case <-tick.C:
		}
	}
}

type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	addr string
}

func (p *process) stop() {
	select {
	case <-p.done:
	default:
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
	_ = os.Remove(p.cmd.Path)
}

// Only a source location crosses into the browser. Compiler messages,
// panic values, source lines and stack traces stay in the terminal.
type location string

var source = regexp.MustCompile(`(?m)^\./([a-zA-Z0-9_./-]+\.go:[0-9]+:[0-9]+):`)
var viewSource = regexp.MustCompile(`(?m)^panic: ((?:pages|layouts|partials)/[a-zA-Z0-9_./-]+\.html): template: [^:\n]+:([0-9]+):`)

func (l *location) match(b []byte) bool {
	if m := source.FindSubmatch(b); m != nil {
		*l = location(m[1])
	} else if m := viewSource.FindSubmatch(b); m != nil {
		*l = location("views/" + string(m[1]) + ":" + string(m[2]))
	}
	return *l != ""
}

// Run the candidate on its own loopback port. Shanraq.Run logs the assigned
// address only after binding. Never publish a partially built candidate.
func launch(ctx context.Context, pkg, path string, diagnostic *location) (*process, error) {
	compiler := tool(ctx, "go", "build", "-mod=readonly", "-o", path, pkg)
	compiler.Stderr = &childlog.Writer{Dst: os.Stderr, Match: diagnostic.match}
	if err := compiler.Run(); err != nil {
		return nil, err
	}
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "HTTP_ADDR=127.0.0.1:0", "HTTP_DRAIN_DELAY=0s", "HTTP_SHUTDOWN_TIMEOUT=2s")
	cmd.WaitDelay = time.Second
	cmd.Stderr = &childlog.Writer{Dst: os.Stderr, Match: diagnostic.match}
	address := make(chan string, 1)
	cmd.Stdout = childlog.Listening(os.Stdout, false, address)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, done: make(chan struct{})}
	go func() { defer close(p.done); _ = cmd.Wait() }()
	select {
	case p.addr = <-address:
		return p, nil
	case <-p.done:
		return nil, errors.New("application exited before listening")
	case <-ctx.Done():
		p.stop()
		return nil, ctx.Err()
	case <-time.After(15 * time.Second):
		p.stop()
		return nil, errors.New("startup timed out waiting for Shanraq.Run")
	}
}
