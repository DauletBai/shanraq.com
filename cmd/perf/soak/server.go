package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"time"

	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

const largeSize = 256 << 10
const textSize = 32 << 10

// Only the child samples the runtime. The generator has its own heap and GC.
type snapshot struct {
	Scheduler             observe.SchedulerStats
	Procs                 int
	At                    int64
	Heap, Live, Allocated uint64
	Goroutines            int
	Cycles                int64
	Pause                 time.Duration
	Ends                  []int64
}

func serve() error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	payload := bytes.Repeat([]byte("x"), largeSize)
	text := string(payload[:textSize])
	monitored := observe.New(observe.Options{}).Measure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, text) }))
	s := &readhttp.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/text" {
			monitored.ServeHTTP(w, r)
		} else if r.URL.Path == "/large" {
			w.Write(payload)
		} else {
			w.Write(payload[:128])
		}
	})}
	go s.Serve(ln)
	defer s.Close()
	out := json.NewEncoder(os.Stdout)
	if err := out.Encode(ln.Addr().String()); err != nil {
		return err
	}
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
	}
	var gc debug.GCStats
	var probe observe.SchedulerProbe
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		metrics.Read(samples)
		debug.ReadGCStats(&gc)
		v := snapshot{
			Scheduler: probe.Sample(), Procs: runtime.GOMAXPROCS(0),
			At: time.Now().UnixNano(), Heap: samples[0].Value.Uint64(),
			Live: samples[1].Value.Uint64(), Allocated: samples[2].Value.Uint64(),
			Goroutines: runtime.NumGoroutine(), Cycles: gc.NumGC, Pause: gc.PauseTotal,
		}
		// Keep the full recent history so a boundary GC can be matched
		// to requests still in flight when the previous sample was taken.
		for _, end := range gc.PauseEnd {
			v.Ends = append(v.Ends, end.UnixNano())
		}
		if err := out.Encode(v); err != nil {
			return err
		}
	}
	return in.Err()
}

func child(ctx context.Context, serverProcs int, run func(string, func() (snapshot, error)) error) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, "serve")
	cmd.Stderr = os.Stderr
	if serverProcs != 0 {
		cmd.Env = append(os.Environ(), "GOMAXPROCS="+strconv.Itoa(serverProcs))
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	out := json.NewDecoder(stdout)
	var addr string
	err = out.Decode(&addr)
	if err == nil {
		err = run(addr, func() (snapshot, error) {
			var v snapshot
			if _, err := io.WriteString(in, "sample\n"); err != nil {
				return v, err
			}
			err := out.Decode(&v)
			return v, err
		})
	}
	in.Close()
	if waitErr := cmd.Wait(); err == nil && waitErr != nil {
		return fmt.Errorf("server: %w", waitErr)
	}
	return err
}
