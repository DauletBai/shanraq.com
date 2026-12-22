package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Each observation is a delta between two cumulative runtime histograms.
// Lower bounds describe sampled runnable waits, not individual HTTP requests.
type waits struct{ samples, slow, lowerNS uint64 }
type waitPair struct{ server, client waits }

func (w waits) valid() bool {
	return w.samples > 0 && w.slow <= w.samples && (w.slow > 0) == (w.lowerNS >= 1_000_000)
}

func readWaits(in io.Reader, data map[scenario]series) (map[scenario][4]waitPair, error) {
	samples := make(map[scenario][4]waitPair)
	scan := bufio.NewScanner(in)
	count := 0
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "scheduler ") {
			continue
		}
		var k scenario
		var r int
		var pair waitPair
		a, b := &pair.server, &pair.client
		_, err := fmt.Sscanf(line, "scheduler %d %s %s %s %d %d %d %d %d %d", &r, &k.server, &k.route, &k.workers, &a.samples, &a.slow, &a.lowerNS, &b.samples, &b.slow, &b.lowerNS)
		if _, ok := data[k]; !ok || err != nil || r < 1 || r > 4 || len(strings.Fields(line)) != 11 || !a.valid() || !b.valid() {
			return nil, fmt.Errorf("invalid scheduler sample: %s", line)
		}
		group := samples[k]
		if group[r-1].server.samples != 0 {
			return nil, fmt.Errorf("duplicate scheduler sample: %s", line)
		}
		group[r-1] = pair
		samples[k] = group
		count++
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if count != 4*len(data) {
		return nil, fmt.Errorf("expected %d scheduler samples, got %d", 4*len(data), count)
	}
	return samples, nil
}

func microseconds(us int64) string {
	if us < 0 {
		return "—"
	}
	return strconv.FormatInt(us, 10)
}

func pauseMicros(c roundCounters) string {
	if c.pauseNS < 0 {
		return "—"
	}
	return fmt.Sprintf("%.3f", float64(c.pauseNS)/1e3)
}

// Keep the time series aligned: a GC total or a cgroup delay in another
// round cannot explain a spike in this one.
func printTailRounds(out io.Writer, name string, timings series, counters [4]roundCounters) {
	for i, c := range counters {
		fmt.Fprintf(out, "| %s | %d | %.3f | %.3f | %s | %s | %s |\n",
			name, i+1, timings[i][3]/1e3, timings[i][7]/1e3,
			microseconds(c.serverThrottleUS), microseconds(c.clientThrottleUS), pauseMicros(c))
	}
}

func printWaits(out io.Writer, k scenario, timings series, pairs [4]waitPair, counters [4]roundCounters) {
	for i, p := range pairs {
		a, b := p.server, p.client
		c := counters[i]
		fmt.Fprintf(out, "| %s | %d | %.3f | %d/%d | %.3f | %d/%d | %.3f | %s | %s | %s |\n", displayName(k.server), i+1, timings[i][7]/1000, a.slow, a.samples, float64(a.lowerNS)/1e6, b.slow, b.samples, float64(b.lowerNS)/1e6, microseconds(c.serverThrottleUS), microseconds(c.clientThrottleUS), pauseMicros(c))
	}
}

// Client counters bracket the timed batch and its stats probes. Require one
// sample per measured round so a missing batch cannot look like zero GC.
type clientMemory struct{ bytes, allocations, cycles uint64 }

func readClientMemory(in io.Reader, data map[scenario]series) (map[scenario][4]clientMemory, error) {
	out := make(map[scenario][4]clientMemory)
	scan := bufio.NewScanner(in)
	rows := 0
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "client-memory ") {
			continue
		}
		var k scenario
		var round int
		var sample clientMemory
		_, err := fmt.Sscanf(line, "client-memory %d %s %s %s %d %d %d", &round, &k.server, &k.route, &k.workers, &sample.bytes, &sample.allocations, &sample.cycles)
		if _, ok := data[k]; !ok || err != nil || round < 1 || round > 4 || len(strings.Fields(line)) != 8 || sample.bytes == 0 || sample.allocations == 0 {
			return nil, fmt.Errorf("invalid client memory sample: %s", line)
		}
		group := out[k]
		if group[round-1].bytes != 0 {
			return nil, fmt.Errorf("duplicate client memory sample: %s", line)
		}
		group[round-1] = sample
		out[k] = group
		rows++
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if rows != 4*len(data) {
		return nil, fmt.Errorf("expected %d client samples, got %d", 4*len(data), rows)
	}
	return out, nil
}
