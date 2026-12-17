// Command soak measures sustained, scheduled HTTP transfers on loopback or a private TLS test network.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
)

type config struct {
	HandlerStats           bool          `json:",omitempty"`
	BufferedJSON           bool          `json:",omitempty"`
	Burst                  bool          `json:",omitempty"`
	ServerMemoryMiB        int           `json:",omitempty"`
	Nanosleep              bool          `json:",omitempty"`
	Lead                   time.Duration `json:",omitempty"`
	Protocol               string        `json:",omitempty"`
	Connections            int           `json:",omitempty"`
	Rate, Workers, Windows int
	Mixed, Text, JSON      bool
}

// The original raw client and HTTP/1.1 each require one socket per worker.
func (cfg config) sockets() int {
	if cfg.Protocol != "h2" {
		return cfg.Workers
	}
	return max(1, cfg.Connections)
}

func (cfg config) validate() error {
	if cfg.ServerMemoryMiB < 0 || cfg.ServerMemoryMiB > 1<<20 || cfg.ServerMemoryMiB != 0 && cfg.Protocol != "" {
		return errors.New("-server-memory-mib requires a local server and a value from 0 to 1048576")
	}
	if cfg.HandlerStats && !cfg.BufferedJSON {
		return errors.New("-handler-stats requires -buffered-json")
	}
	if cfg.BufferedJSON && (cfg.Burst || cfg.Text || cfg.Mixed || cfg.JSON || cfg.Protocol != "") {
		return errors.New("-buffered-json requires the local server and no other workload")
	}
	if cfg.Burst && (cfg.Text || cfg.Mixed || cfg.JSON) {
		return errors.New("-burst requires the default small response workload")
	}
	if cfg.Nanosleep && (cfg.Lead != 0 || cfg.Workers > 32) {
		return errors.New("-nanosleep requires -lead 0 and at most 32 workers")
	}
	if cfg.Lead < 0 || cfg.Lead > time.Millisecond {
		return errors.New("-lead must be between 0 and 1ms")
	}
	if cfg.Protocol != "" && cfg.Protocol != "h1" && cfg.Protocol != "h2" {
		return errors.New("choose -protocol h1 or h2")
	}
	if cfg.Connections < 0 || cfg.Connections > cfg.Workers || (cfg.Connections != 0 && cfg.Protocol != "h2") {
		return errors.New("-connections requires h2 and cannot exceed -workers")
	}
	if cfg.Text && cfg.Mixed || cfg.JSON && (cfg.Text || cfg.Mixed) {
		return errors.New("choose at most one of -text, -mixed and -json")
	}
	if cfg.Workers < 1 || cfg.Workers > 256 || cfg.Rate < cfg.Workers || cfg.Rate > 100000 || cfg.Windows < 1 || cfg.Windows > 720 {
		return errors.New("use 1–256 workers, workers ≤ rate ≤ 100000 and 1–720 measured windows")
	}
	return nil
}

func save(path string, r report) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".soak-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if closeErr := f.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func revision() string {
	var rev string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				rev = s.Value
			}
			if s.Key == "vcs.modified" && s.Value == "true" {
				rev += "-dirty"
			}
		}
	}
	return rev
}

func run() error {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "serve", "serve-buffered", "serve-buffered-stats":
			return serve(os.Args[1])
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "edge" {
		return edgeCommand(os.Args[2:])
	}
	var cfg config
	flag.BoolVar(&cfg.Burst, "burst", false, "warm up with 32 KiB text, then measure 128-byte responses on the same connections")
	flag.IntVar(&cfg.ServerMemoryMiB, "server-memory-mib", 0, "soft Go memory limit for the local server in MiB (0 inherits the environment)")
	resume := flag.Bool("resume", false, "allow TLS 1.3 session resumption across generator preflights")
	target := flag.String("connect", "", "private IPv4:port of a soak edge")
	cert := flag.String("cert", "", "trusted benchmark certificate for -connect")
	flag.StringVar(&cfg.Protocol, "protocol", "", "private TLS comparison using h1 or h2 (default raw HTTP/1.1)")
	flag.IntVar(&cfg.Connections, "connections", 0, "HTTP/2 data connections (default one)")
	flag.DurationVar(&cfg.Lead, "lead", 0, "wake workers early and yield until due (0 to 1ms, costs generator CPU)")
	flag.BoolVar(&cfg.Nanosleep, "nanosleep", false, "use Linux nanosleep instead of Go timers (up to 32 workers)")
	flag.IntVar(&cfg.Rate, "rate", 20000, "scheduled requests per second")
	flag.IntVar(&cfg.Workers, "workers", 128, "concurrent request workers")
	flag.IntVar(&cfg.Windows, "windows", 60, "measured five-second windows after one warmup window")
	flag.BoolVar(&cfg.HandlerStats, "handler-stats", false, "sample local handler duration and server CPU with -buffered-json")
	flag.BoolVar(&cfg.BufferedJSON, "buffered-json", false, "serve a 64 KiB JSON string through the monitored local net/http server")
	flag.BoolVar(&cfg.JSON, "json", false, "alternate small typed JSON responses on a parameterized route")
	flag.BoolVar(&cfg.Text, "text", false, "send 32 KiB strings through observe.Measure")
	flag.BoolVar(&cfg.Mixed, "mixed", false, "schedule a 256 KiB response in every group of 16")
	out := flag.String("out", "soak.json", "JSON report path")
	serverProcs := flag.Int("server-procs", 0, "server GOMAXPROCS (0 inherits the environment)")
	path := flag.String("report", "", "summarize an existing JSON report without starting a server")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *path != "" {
		return replay(*path, os.Stdout)
	}
	if *serverProcs < 0 || *serverProcs > 256 {
		return errors.New("server-procs must be between 0 and 256")
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	if cfg.Nanosleep && runtime.GOOS != "linux" {
		return errLinuxTimer
	}
	r := report{
		Config: cfg, Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		Procs: runtime.GOMAXPROCS(0), StartedUTC: time.Now().UTC().Format(time.RFC3339),
	}
	r.Revision = revision()
	if cfg.BufferedJSON && *target != "" {
		return errors.New("-buffered-json requires the local server")
	}
	if cfg.Protocol != "" && *target == "" {
		return errors.New("-protocol requires -connect and -cert")
	}
	if *resume && *target == "" {
		return errors.New("-resume needs -connect and -cert")
	}
	if (*target == "") != (*cert == "") || (*target != "" && *serverProcs != 0) {
		return errors.New("use -connect and -cert together, without -server-procs")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.Windows+1)*interval+30*time.Second)
	defer cancel()
	var err error
	if *target != "" {
		err = cfg.network(ctx, *target, *cert, *resume, &r)
	} else {
		err = cfg.child(ctx, *serverProcs, func(addr string, sample func() (snapshot, error)) error {
			return cfg.measure(ctx, addr, sample, &r)
		})
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := save(*out, r); err != nil {
		return err
	}
	r.summary(os.Stdout)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
