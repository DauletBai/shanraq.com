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
	"sync/atomic"
	"time"

	"shanraq.com"
	settings "shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

const largeSize = 256 << 10
const textSize = 32 << 10

// Only the child samples the runtime. The generator has its own heap and GC.
type snapshot struct {
	Handlers              *handlerStats `json:",omitempty"`
	ServerCPU             time.Duration `json:",omitempty"`
	PeakPerConn           int64         `json:",omitempty"`
	UpstreamDials         uint64        `json:",omitempty"`
	TCP                   *tcpStats     `json:",omitempty"`
	Remote                bool          `json:"-"`
	Scheduler             observe.SchedulerStats
	Procs                 int
	At                    int64
	Heap, Live, Allocated uint64
	Objects               uint64 `json:",omitempty"`
	Goroutines            int
	Cycles                int64
	Pause                 time.Duration
	Ends                  []int64
}

func itemHandler() http.Handler {
	type item struct {
		ID        string `json:"id"`
		Available bool   `json:"available"`
	}
	mux := http.NewServeMux()
	mux.Handle("GET /items/{id}", shanraq.JSON(http.StatusOK, func(r *http.Request) (item, error) {
		id := r.PathValue("id")
		return item{id, id == "42"}, nil
	}))
	return mux
}

func workload(edge bool) http.Handler {
	payload := bytes.Repeat([]byte("x"), largeSize)
	text := string(payload[:textSize])
	monitored := observe.New(observe.Options{}).Measure(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, text) }))
	items := itemHandler()
	// Give all TLS backends identical framing for larger transfers.
	textLen, largeLen := strconv.Itoa(textSize), strconv.Itoa(largeSize)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/text" {
			if edge {
				w.Header().Set("Content-Length", textLen)
			}
			monitored.ServeHTTP(w, r)
		} else if r.URL.Path == "/large" {
			if edge {
				w.Header().Set("Content-Length", largeLen)
			}
			w.Write(payload)
		} else if r.URL.Path == "/small" {
			w.Write(payload[:128])
		} else {
			items.ServeHTTP(w, r)
		}
	})
}

const bufferedSize = 64 << 10

func bufferedHandler() http.Handler {
	value := string(expected[:bufferedSize-2])
	mux := new(shanraq.Mux)
	mux.Handle("GET /data", shanraq.JSON(http.StatusOK, func(*http.Request) (string, error) { return value, nil }))
	return shanraq.Handler(settings.HTTP{Production: true, AllowedHosts: []string{"test"}}, mux)
}

// Count overlap across connections for the local HTTP/1.1 workload.
func (t *handlerTimings) wrapLocal(next http.Handler) http.Handler {
	var active atomic.Int64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		start := time.Now()
		next.ServeHTTP(w, r)
		elapsed := time.Since(start)
		active.Add(-1)
		t.record(n, elapsed)
	})
}

func serve(mode string) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	var s interface {
		Serve(net.Listener) error
		Close() error
	}
	var timings *handlerTimings
	if mode != "serve" {
		h := bufferedHandler()
		if mode == "serve-buffered-stats" {
			timings = new(handlerTimings)
			h = timings.wrapLocal(h)
		}
		s = shanraq.NewServer(h)
	} else {
		s = &readhttp.Server{Handler: workload(false)}
	}
	go s.Serve(ln)
	defer s.Close()
	out := json.NewEncoder(os.Stdout)
	if err := out.Encode(ln.Addr().String()); err != nil {
		return err
	}
	sample := sampler()
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		v := sample()
		if timings != nil {
			v.Handlers = timings.take()
			v.ServerCPU = processCPU()
		}
		if err := out.Encode(v); err != nil {
			return err
		}
	}
	return in.Err()
}

func sampler() func() snapshot {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
		{Name: "/gc/heap/allocs:objects"},
	}
	var gc debug.GCStats
	var probe observe.SchedulerProbe
	return func() snapshot {
		metrics.Read(samples)
		debug.ReadGCStats(&gc)
		v := snapshot{
			Scheduler: probe.Sample(), Procs: runtime.GOMAXPROCS(0),
			At: time.Now().UnixNano(), Heap: samples[0].Value.Uint64(),
			Objects: samples[3].Value.Uint64(),
			Live:    samples[1].Value.Uint64(), Allocated: samples[2].Value.Uint64(),
			Goroutines: runtime.NumGoroutine(), Cycles: gc.NumGC, Pause: gc.PauseTotal,
		}
		// Keep the full recent history so a boundary GC can be matched
		// to requests still in flight when the previous sample was taken.
		for _, end := range gc.PauseEnd {
			v.Ends = append(v.Ends, end.UnixNano())
		}
		return v
	}
}

func (cfg config) child(ctx context.Context, serverProcs int, run func(string, func() (snapshot, error)) error) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	mode := "serve"
	if cfg.HandlerStats {
		mode = "serve-buffered-stats"
	} else if cfg.BufferedJSON {
		mode = "serve-buffered"
	}
	cmd := exec.CommandContext(ctx, exe, mode)
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if serverProcs != 0 {
		cmd.Env = append(cmd.Env, "GOMAXPROCS="+strconv.Itoa(serverProcs))
	}
	if memoryMiB := cfg.ServerMemoryMiB; memoryMiB != 0 {
		cmd.Env = append(cmd.Env, "GOMEMLIMIT="+strconv.Itoa(memoryMiB)+"MiB")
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
