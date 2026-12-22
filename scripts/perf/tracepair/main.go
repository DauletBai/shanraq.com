// Command tracepair correlates two runtime traces from a single Linux VM.
// The workload has one outstanding GET per TCP connection and no pipelining.
package main

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"sort"
	"strings"

	"golang.org/x/exp/trace"
)

type marker struct {
	at    int64
	phase string
	gid   trace.GoID
}

type span struct{ from, to int64 }

type recording struct {
	ports                             map[string][]marker
	ready                             map[trace.GoID][]span
	network, afterNetwork, afterYield map[trace.GoID][]span
	initialWait                       map[trace.GoID][]span
	pauses                            []span
	assists                           map[trace.GoID][]span
}

func newRecording() *recording {
	return &recording{
		ports:        make(map[string][]marker),
		ready:        make(map[trace.GoID][]span),
		assists:      make(map[trace.GoID][]span),
		network:      make(map[trace.GoID][]span),
		afterNetwork: make(map[trace.GoID][]span),
		afterYield:   make(map[trace.GoID][]span),
		initialWait:  make(map[trace.GoID][]span),
	}
}

// Attribute a runnable interval by its entry transition only. A goroutine
// already waiting at trace start has no recorded blocking reason.
type stateStart struct {
	at     int64
	reason string
}

func (rec *recording) transition(starts map[trace.GoID]stateStart, g trace.GoID, from, to trace.GoState, reason string, t int64) {
	prev, seen := starts[g]
	delete(starts, g)
	if seen && from == trace.GoRunnable {
		s := span{prev.at, t}
		rec.ready[g] = append(rec.ready[g], s)
		switch prev.reason {
		case "network":
			rec.afterNetwork[g] = append(rec.afterNetwork[g], s)
		case "runtime.Gosched":
			rec.afterYield[g] = append(rec.afterYield[g], s)
		}
	}
	if to == trace.GoWaiting && (from == trace.GoUndetermined || reason == "network") {
		starts[g] = stateStart{t, reason}
	}
	if from == trace.GoWaiting && seen {
		if prev.reason == "network" {
			rec.network[g] = append(rec.network[g], span{prev.at, t})
		} else {
			rec.initialWait[g] = append(rec.initialWait[g], span{prev.at, t})
		}
	}
	if to == trace.GoRunnable {
		// An unblock event itself doesn't tell us why the goroutine parked.
		if from == trace.GoWaiting {
			reason = prev.reason
		}
		starts[g] = stateStart{t, reason}
	}
}

func read(path string) (*recording, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := trace.NewReader(f)
	if err != nil {
		return nil, err
	}
	rec := newRecording()
	var pauseStart int64
	assists := make(map[trace.GoID]int64)
	var offset int64
	synced := false
	starts := make(map[trace.GoID]stateStart)
	for {
		e, err := r.ReadEvent()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if e.Kind() == trace.EventSync {
			if snap := e.Sync().ClockSnapshot; snap != nil && !synced {
				// Linux containers on this bridge share CLOCK_MONOTONIC.
				offset = int64(snap.Mono) - int64(snap.Trace)
				synced = true
			}
			continue
		}
		if !synced {
			return nil, fmt.Errorf("%s: missing clock snapshot", path)
		}
		t := int64(e.Time()) + offset
		switch e.Kind() {
		case trace.EventRangeBegin, trace.EventRangeEnd:
			d := e.Range()
			if strings.HasPrefix(d.Name, "stop-the-world (") {
				if e.Kind() == trace.EventRangeBegin {
					pauseStart = t
				} else if pauseStart != 0 {
					rec.pauses = append(rec.pauses, span{pauseStart, t})
					pauseStart = 0
				}
			}
			if d.Name == "GC mark assist" && d.Scope.Kind == trace.ResourceGoroutine {
				g := d.Scope.Goroutine()
				if e.Kind() == trace.EventRangeBegin {
					assists[g] = t
				} else if start, ok := assists[g]; ok {
					rec.assists[g] = append(rec.assists[g], span{start, t})
					delete(assists, g)
				}
			}
		case trace.EventLog:
			l := e.Log()
			rec.ports[l.Message] = append(rec.ports[l.Message], marker{t, l.Category, e.Goroutine()})
		case trace.EventStateTransition:
			st := e.StateTransition()
			if st.Resource.Kind != trace.ResourceGoroutine {
				continue
			}
			g := st.Resource.Goroutine()
			from, to := st.Goroutine()
			rec.transition(starts, g, from, to, st.Reason, t)
		}
	}
	if !synced {
		return nil, fmt.Errorf("%s: missing clock snapshot", path)
	}
	return rec, nil
}

// Count only the part of each runnable interval inside the client's request.
// Do not count time blocked in netpoll or executing a syscall as runnable.
func wait(spans []span, begin, end int64) int64 {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].to > begin })
	var total int64
	for _, s := range spans[i:] {
		if s.from >= end {
			break
		}
		total += min(end, s.to) - max(begin, s.from)
	}
	return total
}

type sample struct {
	port           string
	seq            int
	start, elapsed int64

	// Disjoint intervals from client start to completion.
	toRead, handler           int64
	writeToRead, clientFinish int64

	// These measurements may overlap the above intervals and one another.
	clientReady, serverReady               int64
	serverNetwork, serverWake, serverYield int64
	serverInitial, serverOtherReady        int64
	clientNetwork, clientWake              int64
	clientWrite, serverWrite               int64
	clientPause, serverPause               int64
	clientAssist, serverAssist             int64
}

func ordered(events []marker, phases ...string) bool {
	for i, e := range events {
		if e.phase != phases[i%len(phases)] || e.gid != events[0].gid || i > 0 && e.at < events[i-1].at {
			return false
		}
	}
	return true
}

func match(client, server *recording, workers, count int) ([]sample, error) {
	if workers <= 0 || count <= 0 || count%workers != 0 || len(client.ports) != workers || len(server.ports) != workers {
		return nil, fmt.Errorf("unexpected socket counts: client %d server %d expected %d", len(client.ports), len(server.ports), workers)
	}
	rows := make([]sample, 0, count)
	for port, c := range client.ports {
		s := server.ports[port]
		if len(c) != 4*(count/workers) || len(s) != 3*(count/workers) || !ordered(c, "begin", "sent", "read", "end") || !ordered(s, "read", "write", "sent") {
			return nil, fmt.Errorf("port %s: invalid or incomplete markers (%d client, %d server)", port, len(c), len(s))
		}
		for i := range count / workers {
			a, b := c[4*i:], s[3*i:]
			begin, end := a[0].at, a[3].at
			// The peer can run before Write returns. Check causal boundaries only.
			if b[0].at < begin || b[1].at > a[2].at {
				return nil, fmt.Errorf("unmatched clocks or request on port %s #%d: %d %d %d %d", port, i+1, begin, b[0].at, b[1].at, a[2].at)
			}
			row := sample{
				port: port, seq: i + 1, start: begin, elapsed: end - begin,
				toRead:        b[0].at - begin,
				handler:       b[1].at - b[0].at,
				writeToRead:   a[2].at - b[1].at,
				clientFinish:  end - a[2].at,
				clientWrite:   a[1].at - begin,
				serverWrite:   b[2].at - b[1].at,
				clientReady:   wait(client.ready[a[0].gid], begin, end),
				serverReady:   wait(server.ready[b[0].gid], begin, b[1].at),
				serverNetwork: wait(server.network[b[0].gid], begin, b[0].at),
				serverInitial: wait(server.initialWait[b[0].gid], begin, b[0].at),
				serverWake:    wait(server.afterNetwork[b[0].gid], begin, b[0].at),
				serverYield:   wait(server.afterYield[b[0].gid], begin, b[0].at),
				clientNetwork: wait(client.network[a[0].gid], a[1].at, a[2].at),
				clientWake:    wait(client.afterNetwork[a[0].gid], a[1].at, a[2].at),
				clientPause:   wait(client.pauses, begin, end),
				serverPause:   wait(server.pauses, begin, b[1].at),
				clientAssist:  wait(client.assists[a[0].gid], begin, end),
				serverAssist:  wait(server.assists[b[0].gid], begin, b[1].at),
			}
			row.serverOtherReady = wait(server.ready[b[0].gid], begin, b[0].at) - row.serverWake - row.serverYield
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b sample) int {
		return cmp.Or(cmp.Compare(b.elapsed, a.elapsed), cmp.Compare(a.start, b.start), cmp.Compare(a.port, b.port))
	})
	return rows, nil
}

// The input is slowest first. Use means for the same requests so the
// four phase durations add back to the mean end-to-end time.
func summarize(w io.Writer, rows []sample) {
	tail := rows[:(len(rows)+99)/100]
	var sum sample
	for _, r := range tail {
		sum.elapsed += r.elapsed
		sum.toRead += r.toRead
		sum.handler += r.handler
		sum.writeToRead += r.writeToRead
		sum.clientFinish += r.clientFinish
		sum.clientReady += r.clientReady
		sum.serverReady += r.serverReady
		sum.serverNetwork += r.serverNetwork
		sum.serverWake += r.serverWake
		sum.serverYield += r.serverYield
		sum.serverInitial += r.serverInitial
		sum.serverOtherReady += r.serverOtherReady
		sum.clientNetwork += r.clientNetwork
		sum.clientWake += r.clientWake
	}
	us := func(t int64) float64 { return float64(t) / float64(len(tail)) / 1000 }
	fmt.Fprintf(w, "Slowest 1%% (%d/%d), traced means in us, diagnostic only\n", len(tail), len(rows))
	fmt.Fprintf(w, "total %.2f = to server read %.2f + read to write %.2f + to client read %.2f + validation %.2f\n",
		us(sum.elapsed), us(sum.toRead), us(sum.handler), us(sum.writeToRead), us(sum.clientFinish))
	fmt.Fprintf(w, "Runnable time within these phases (us): client %.2f, server before write %.2f\n",
		us(sum.clientReady), us(sum.serverReady))
	fmt.Fprintf(w, "Before server read (us): blocked on network %.2f, initial wait (unknown) %.2f, runnable after network %.2f, runnable after Gosched %.2f, other runnable %.2f\n",
		us(sum.serverNetwork), us(sum.serverInitial), us(sum.serverWake), us(sum.serverYield), us(sum.serverOtherReady))
	fmt.Fprintf(w, "Client sent to read (us): blocked on network %.2f, runnable after network %.2f\n",
		us(sum.clientNetwork), us(sum.clientWake))
	reportGC(w, "slowest", tail)
	reportGC(w, "remaining", rows[len(tail):])
}

// An overlap is a wall-clock interval, including any time waiting to run.
// Never add these durations to runnable waits or interpret them as GC CPU.
func reportGC(w io.Writer, group string, rows []sample) {
	if len(rows) == 0 {
		return
	}
	var client, server, clientPause, serverPause int
	for _, r := range rows {
		if r.clientAssist > 0 {
			client++
		}
		if r.serverAssist > 0 {
			server++
		}
		if r.clientPause > 0 {
			clientPause++
		}
		if r.serverPause > 0 {
			serverPause++
		}
	}
	fmt.Fprintf(w, "GC overlap (%s, n=%d) client assist=%d STW=%d, server before write assist=%d STW=%d\n",
		group, len(rows), client, clientPause, server, serverPause)
}

func main() {
	workers := flag.Int("connections", 0, "required number of TCP connections")
	flag.Parse()
	if flag.NArg() != 2 || (*workers != 256 && *workers != 512 && *workers != 1024) {
		log.Fatal("usage: tracepair -connections 256|512|1024 client.trace server.trace")
	}
	c, err := read(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	s, err := read(flag.Arg(1))
	if err != nil {
		log.Fatal(err)
	}
	rows, err := match(c, s, *workers, 16384)
	if err != nil {
		log.Fatal(err)
	}
	summarize(os.Stderr, rows)
	if err := writeCSV(os.Stdout, rows); err != nil {
		log.Fatal(err)
	}
}

func writeCSV(w io.Writer, rows []sample) error {
	out := bufio.NewWriter(w)
	fmt.Fprintln(out, "port,request,start_ns,elapsed_us,client_runnable_us,server_runnable_before_write_us,client_write_us,begin_to_server_read_us,server_read_to_write_us,server_write_us,client_read_to_end_us,server_write_to_client_read_us,client_stw_us,server_stw_before_write_us,client_assist_us,server_assist_before_write_us,server_network_wait_us,server_runnable_after_network_us,server_runnable_after_yield_us,client_network_wait_us,client_runnable_after_network_us,server_initial_wait_us,server_other_runnable_before_read_us")
	for _, r := range rows {
		fmt.Fprintf(out, "%s,%d,%d", r.port, r.seq, r.start)
		for _, v := range []int64{r.elapsed, r.clientReady, r.serverReady, r.clientWrite, r.toRead, r.handler, r.serverWrite, r.clientFinish, r.writeToRead, r.clientPause, r.serverPause, r.clientAssist, r.serverAssist, r.serverNetwork, r.serverWake, r.serverYield, r.clientNetwork, r.clientWake, r.serverInitial, r.serverOtherReady} {
			fmt.Fprintf(out, ",%.3f", float64(v)/1e3)
		}
		fmt.Fprintln(out)
	}
	return out.Flush()
}
