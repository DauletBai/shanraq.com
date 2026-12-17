package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sync/atomic"
	"time"
)

// The final bucket includes durations above the largest inclusive bound.
var upperUS = [...]int64{5, 10, 25, 50, 100, 250, 500, 1000, 2000, 5000, 10000}

type handlerBins [len(upperUS) + 1]uint64
type handlerStats struct{ Solo, Overlap handlerBins }
type handlerTimings struct {
	solo, overlap [len(upperUS) + 1]atomic.Uint64
}

func (t *handlerTimings) record(active int64, d time.Duration) {
	bins := &t.solo
	if active > 1 {
		bins = &t.overlap
	}
	i := 0
	for i < len(upperUS) && d > time.Duration(upperUS[i])*time.Microsecond {
		i++
	}
	bins[i].Add(1)
}

// A completion racing the control sample belongs to exactly one interval.
// Bins are sampled independently of the generator's scheduled start times.
func (t *handlerTimings) take() *handlerStats {
	var h handlerStats
	for i := range h.Solo {
		h.Solo[i] = t.solo[i].Swap(0)
		h.Overlap[i] = t.overlap[i].Swap(0)
	}
	return &h
}

func (b handlerBins) describe() string {
	var n uint64
	for _, v := range b {
		n += v
	}
	if n == 0 {
		return "0 completions"
	}
	rank := n - n/100
	for i, v := range b {
		if v >= rank {
			if i == len(upperUS) {
				return fmt.Sprintf("%d completions, p99 >%d µs", n, upperUS[i-1])
			}
			return fmt.Sprintf("%d completions, p99 ≤%d µs", n, upperUS[i])
		}
		rank -= v
	}
	return "invalid count"
}

func (r report) streamSummary(out io.Writer) {
	if r.Config.Protocol == "h2" && r.Edge.MaxStreams > 0 {
		fmt.Fprintf(out, "HTTP/2 limit %d streams per connection\n", r.Edge.MaxStreams)
	}
	if r.Edge.Profiled {
		fmt.Fprintln(out, "Server profiling enabled, diagnostic run")
	}
	if !r.Edge.StreamStats {
		return
	}
	r.handlerSummary(out)
}

func (r report) handlerSummary(out io.Writer) {
	var h handlerStats
	var cpu float64
	for _, w := range r.Windows {
		if w.Handlers == nil {
			return
		}
		for i := range h.Solo {
			h.Solo[i] += w.Handlers.Solo[i]
			h.Overlap[i] += w.Handlers.Overlap[i]
		}
		if w.ServerCPUUS <= 0 {
			cpu = -1
		} else if cpu >= 0 {
			cpu += w.ServerCPUUS
		}
	}
	fmt.Fprintf(out, "Handler alone at entry: %s\nHandler overlap at entry: %s\n", h.Solo.describe(), h.Overlap.describe())
	if r.Config.HandlerStats {
		var slow, total uint64
		for i, n := range h.Solo {
			count := n + h.Overlap[i]
			total += count
			if i > 0 && upperUS[i-1] >= 2000 {
				slow += count
			}
		}
		fmt.Fprintf(out, "Local handler completions >2 ms: %d of %d (sampled independently of RTT)\n", slow, total)
	}
	if cpu > 0 {
		fmt.Fprintf(out, "Server CPU %.3f seconds per scheduled second\n", cpu/(float64(len(r.Windows))*micros(interval)))
	}
}

// Only the standalone edge command changes process-wide runtime sampling.
// Never mount a profiling handler or include file paths in control responses.
func profileEdge(dir string, run func() error) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	create := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(dir, name+".pprof"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	}
	cpu, err := create("cpu")
	if err != nil {
		return err
	}
	if err := pprof.StartCPUProfile(cpu); err != nil {
		cpu.Close()
		return err
	}
	old := runtime.SetMutexProfileFraction(10)
	runtime.SetBlockProfileRate(1_000_000)
	err = run()
	runtime.SetBlockProfileRate(0)
	runtime.SetMutexProfileFraction(old)
	pprof.StopCPUProfile()
	err = errors.Join(err, cpu.Close())
	for _, name := range []string{"mutex", "block"} {
		f, e := create(name)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		err = errors.Join(err, pprof.Lookup(name).WriteTo(f, 0), f.Close())
	}
	return err
}
