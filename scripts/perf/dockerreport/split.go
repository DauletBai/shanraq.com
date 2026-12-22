package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"shanraq.com/scripts/perf/rate"
)

// The driver hashes "baseline" and the absolute path to the compare binary.
// Recognize an empty overlay too, even when a report is replayed later.
func identicalBuilds(r io.Reader) (bool, error) {
	var base, candidate string
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		hash, path, ok := strings.Cut(scan.Text(), "  ")
		if !ok || len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		switch {
		case path == "baseline":
			base = hash
		case strings.HasSuffix(path, "/compare"):
			candidate = hash
		}
	}
	return base != "" && base == candidate, scan.Err()
}

// Match by round before sorting. Comparing independent medians can hide
// large swings after a CPU set swap. This diagnostic has no release vote.
func printTailPairs(w io.Writer, baseline, candidate series) {
	const p999 = 7
	var changes [4]float64
	var lower, higher int
	for i := range baseline {
		a, b := baseline[i][p999], candidate[i][p999]
		changes[i] = 100 * (b/a - 1)
		if b < a {
			lower++
		} else if b > a {
			higher++
		}
	}
	slices.Sort(changes[:])
	fmt.Fprintf(w, "\nPaired p99.9 change by round (lower is better) — median %+.2f%%, range %+.2f%% to %+.2f%%. Lower in %d, higher in %d, tied in %d.\n",
		(changes[1]+changes[2])/2, changes[0], changes[3], lower, higher, len(changes)-lower-higher)
}

func displayName(name string) string {
	switch name {
	case "readhttp":
		return "Shanraq readhttp"
	case "jethttp":
		return "Shanraq jethttp"
	}
	return name
}

// Cross-check the masks and run order recorded at the client barrier.
// A full matrix alone cannot show whether the client shared a server CPU.
func (s suite) checkSplitLog(r io.Reader) error {
	scan := bufio.NewScanner(r)
	next := func() string {
		for scan.Scan() {
			if strings.HasPrefix(scan.Text(), "split ") {
				return scan.Text()
			}
		}
		return ""
	}
	for round := range 4 {
		server, client := rate.CPUSet("split", round)
		for i := range 2 {
			build := s.builds[i^(round%2)]
			for j := range 2 {
				workers := s.connections[j^(round%2)]
				for k := range 2 {
					route := routes[k^(round/2)]
					want := fmt.Sprintf("split round=%d build=%s route=%s workers=%s server=%s client=%s", round+1, build, route, workers, server, client)
					if got := next(); got != want {
						return fmt.Errorf("expected placement %q, got %q", want, got)
					}
				}
			}
		}
	}
	if next() != "" {
		return fmt.Errorf("unexpected extra placement record")
	}
	return scan.Err()
}

type variation struct{ deltaUS, reads, writes float64 }

// The client computes absolute differences on unsorted per-socket samples.
// Exactly one adjacent pair is missing per connection. /proc counters also
// include the boundary samples and are not packet counts.
func readVariation(in io.Reader, data map[scenario]series, count int) (map[scenario][4]variation, error) {
	out := make(map[scenario][4]variation)
	scan := bufio.NewScanner(in)
	rows := 0
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "variation ") {
			continue
		}
		var k scenario
		var round, pairs int
		var ns, reads, writes uint64
		_, err := fmt.Sscanf(line, "variation %d %s %s %s %d %d %d %d", &round, &k.server, &k.route, &k.workers, &ns, &pairs, &reads, &writes)
		workers, e := strconv.Atoi(k.workers)
		if _, ok := data[k]; !ok || err != nil || e != nil || len(strings.Fields(line)) != 9 || round < 1 || round > 4 || pairs != count-workers || pairs <= 0 || ns == 0 || reads == 0 || writes == 0 {
			return nil, fmt.Errorf("invalid latency variation: %s", line)
		}
		v := out[k]
		if v[round-1].deltaUS != 0 {
			return nil, fmt.Errorf("duplicate latency variation: %s", line)
		}
		v[round-1] = variation{float64(ns) / float64(pairs) / 1e3, float64(reads) / float64(count), float64(writes) / float64(count)}
		out[k] = v
		rows++
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if rows != 4*len(data) {
		return nil, fmt.Errorf("expected %d latency variation samples, got %d", 4*len(data), rows)
	}
	return out, nil
}
