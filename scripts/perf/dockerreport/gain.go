package main

import (
	"fmt"
	"io"
	"strconv"
)

// One vote per route, connection count and metric, using unrounded medians.
// A tie (including zero cost) cannot count as an improvement.
type gainScore struct {
	improved, regressed, total int
}

func (g *gainScore) add(before, after float64, higher bool, threshold int) string {
	g.total++
	switch {
	case higher && after < before, !higher && after > before:
		g.regressed++
		return "REGRESSION"
	case before == after:
		return "STABLE"
	case higher && after*100 >= before*float64(100+threshold),
		!higher && after*100 <= before*float64(100-threshold):
		g.improved++
		return "IMPROVED"
	default:
		return "STABLE"
	}
}

// A borderline result is eligible for review, never automatic publication.
func (g gainScore) verdict() string {
	switch {
	case g.total == 0 || g.regressed != 0 || 10*g.improved < 7*g.total:
		return "REJECT"
	case 10*g.improved < 8*g.total:
		return "REVIEW"
	default:
		return "TARGET"
	}
}

// Fix the policy before reading any results. Require at least 100 nominal
// observations in the slowest 0.1% per round to score p99.9. The dedicated
// extreme and retained probes can block release but never earn extra votes.
func (s suite) metricRole(name string) string {
	switch name {
	case "req/s", "p95_us", "p99_us", "rss_MiB", "cpu_us/req":
		return "primary"
	case "p99.9_us":
		requests, _ := strconv.Atoi(s.requests)
		if requests >= 100000 {
			return "primary"
		}
	case "p99.99_us", "live_MiB", "stack_MiB":
		return "guard"
	}
	return "diagnostic"
}

// checkGain takes the complete matrices validated by read and memoryLog.
func (s suite) checkGain(w io.Writer, data map[scenario]series, counters map[scenario][4]roundCounters, minimum int) error {
	names := [10]string{"req/s", "p50_us", "p95_us", "p99_us", "", "rss_MiB", "", "p99.9_us", "cpu_us/req"}
	if s.extremeTail() {
		names[9] = "p99.99_us"
	}
	mem := []string{"B/req", "allocs/req", "GC_cycles", "pause_ns"}
	if s.postGC {
		mem = append(mem, "live_MiB", "stack_MiB")
	}
	var score, all, guards gainScore
	fmt.Fprintln(w, "route connections metric baseline candidate gain result role")
	for _, route := range routes {
		for _, n := range s.connections {
			var rows, costs [2]values
			for i, build := range s.builds {
				k := scenario{route, n, build}
				rows[i] = summarize(build, data[k]).median
				var samples series
				for j, c := range counters[k] {
					if c.pauseNS < 0 || c.memory[0] == 0 {
						return fmt.Errorf("missing memory or pause data for %v round %d", k, j+1)
					}
					m := c.memory
					samples[j] = values{m[0], m[1], m[2], float64(c.pauseNS), m[3], m[4]}
				}
				costs[i] = summarize(build, samples).median
			}
			check := func(name string, a, b float64, higher bool) {
				change := "n/a"
				if a > 0 {
					gain := (a - b) / a * 100
					if higher {
						gain = -gain
					}
					change = fmt.Sprintf("%+.3f%%", gain)
				}
				role := s.metricRole(name)
				result := all.add(a, b, higher, minimum)
				switch role {
				case "primary":
					score.add(a, b, higher, minimum)
				case "guard":
					guards.add(a, b, higher, minimum)
				}
				fmt.Fprintf(w, "%s %s %s %.9g %.9g %s %s %s\n", route, n, name, a, b, change, result, role)
			}
			for i, name := range names {
				if name != "" {
					check(name, rows[0][i], rows[1][i], i == 0)
				}
			}
			for i, name := range mem {
				check(name, costs[0][i], costs[1][i], false)
			}
		}
	}
	fmt.Fprintf(w, "All metrics: %d/%d improved, %d regressions. Guard regressions: %d/%d.\n", all.improved, all.total, all.regressed, guards.regressed, guards.total)
	decision := score.verdict()
	if guards.regressed != 0 {
		decision = "REJECT"
	}
	fmt.Fprintf(w, "Primary at least %d%%: %d/%d, stable: %d, regressions: %d, decision: %s\n",
		minimum, score.improved, score.total, score.total-score.improved-score.regressed, score.regressed, decision)
	if decision == "REJECT" {
		return fmt.Errorf("need improvements in at least 70%% of primary checks and zero primary or guard regressions")
	}
	return nil
}
