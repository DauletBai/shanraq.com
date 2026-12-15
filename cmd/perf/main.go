// Command perf measures verified HTTP requests against isolated loopback servers.
package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
)

type settings struct {
	Workers  int `json:"workers"`
	Warmup   int `json:"warmup"`
	Requests int `json:"requests"`
	Runs     int `json:"runs"`
}

func (c settings) validate() error {
	if c.Workers < 1 || c.Workers > 512 || c.Warmup < c.Workers || c.Warmup > 1000000 || c.Requests < c.Workers || c.Requests > 10000000 || c.Runs < 1 || c.Runs > 100 {
		return errors.New("use 1–512 workers, 1–100 runs, at least one warmup and measured request per worker, up to 1M warmup and 10M measured requests")
	}
	return nil
}

func run(ctx context.Context) error {
	var cfg settings
	flag.IntVar(&cfg.Workers, "workers", 8, "concurrent clients")
	flag.IntVar(&cfg.Warmup, "warmup", 200, "untimed requests per case per run")
	flag.IntVar(&cfg.Requests, "requests", 5000, "measured requests per case per run")
	flag.IntVar(&cfg.Runs, "runs", 5, "repetitions per case")
	out := flag.String("out", "", "write a JSON report")
	resume := flag.Bool("resume", false, "continue a shorter run from the output report")
	base := flag.String("baseline", "", "compare against an earlier JSON report")
	tolerance := flag.Float64("tolerance", 30, "maximum percentage loss in RPS or increase in p95 and p99")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	if !(*tolerance >= 0 && *tolerance < 100) {
		return errors.New("tolerance must be in [0,100)")
	}
	report := newReport(cfg)
	var previous reportData
	if *base != "" {
		a, _ := os.Stat(*base)
		binfo, _ := os.Stat(*out)
		if *base == *out || a != nil && binfo != nil && os.SameFile(a, binfo) {
			return errors.New("baseline and output must be separate files")
		}
		b, err := os.ReadFile(*base)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &previous); err != nil {
			return err
		}
		if previous.Environment != report.Environment || previous.Settings != cfg {
			return errors.New("incompatible benchmark environment or settings")
		}
	}
	fmt.Printf("%s %s/%s, GOMAXPROCS=%d, %d workers, %d requests × %d runs\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), cfg.Workers, cfg.Requests, cfg.Runs)
	var cases []activeCase
	for _, t := range targets() {
		group, stop, err := start(t)
		if err != nil {
			return err
		}
		defer stop()
		cases = append(cases, group...)
	}
	first := 0
	if *resume {
		b, err := os.ReadFile(*out)
		if err != nil {
			return err
		}
		var partial reportData
		if err := json.Unmarshal(b, &partial); err != nil {
			return err
		}
		if err := report.resume(partial, cases); err != nil {
			return err
		}
		first = partial.Settings.Runs
	}
	for round := first; round < cfg.Runs; round++ {
		for i := range cases {
			c := cases[(i+round)%len(cases)]
			result, err := c.measure(ctx, cfg)
			if err != nil {
				return err
			}
			report.Samples[c.name] = append(report.Samples[c.name], result)
		}
	}
	report.print()
	if *out != "" {
		b, err := json.Marshal(report)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*out, append(b, '\n'), 0644); err != nil {
			return err
		}
	}
	if *base != "" {
		return compare(previous, report, *tolerance)
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
