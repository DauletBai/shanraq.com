package main

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"shanraq.com/scripts/perf/rate"
)

const rateHeader = "round,server,route,connections,target_rps,verified,in_window,within_10ms,expired,woke_late,lag99_us,rtt99_us,p50_us,p99_us,p999_us,p9999_us,elapsed_us,server_cpu_pct,client_cpu_pct,server_gc,client_gc,server_throttle_us,client_throttle_us,errors"

type rateKey struct {
	server, route string
	target        int
}

// Parse integer counts separately so a fractional or overflowing value cannot
// be rounded into a valid request budget.
func parseWindow(row, names []string, seconds int, levels []int) (rateKey, int, values, error) {
	var x [24]float64
	for i, field := range row {
		if i == 1 || i == 2 {
			continue
		}
		var err error
		if i >= 10 && i <= 18 {
			x[i], err = strconv.ParseFloat(field, 64)
		} else {
			var n int64
			n, err = strconv.ParseInt(field, 10, 53)
			x[i] = float64(n)
		}
		missingThrottle := (i == 21 || i == 22) && x[i] == -1
		if err != nil || math.IsNaN(x[i]) || math.IsInf(x[i], 0) || (x[i] < 0 && !missingThrottle) {
			return rateKey{}, 0, values{}, fmt.Errorf("invalid column %d", i+1)
		}
	}
	key := rateKey{row[1], row[2], int(x[4])}
	if x[0] < 1 || x[0] > 4 || !slices.Contains(names, key.server) || !slices.Contains(routes, key.route) ||
		x[3] != rate.Workers || !slices.Contains(levels, key.target) || x[23] != 0 {
		return key, 0, values{}, fmt.Errorf("unexpected configuration or nonzero errors")
	}
	target, verified, inWindow, onTime := x[4]*float64(seconds), x[5], x[6], x[7]
	if verified == 0 || verified+x[8]+x[9] != target || inWindow > verified || onTime > verified {
		return key, 0, values{}, fmt.Errorf("inconsistent request counts")
	}
	lag, rtt, p50, p99, p999, p9999, elapsed := x[10], x[11], x[12], x[13], x[14], x[15], x[16]
	lastDueUS := math.Floor(1e9*(target-1)/x[4]) / 1000
	if lag >= float64(rate.MaxLag/time.Microsecond) || lag > p99 || rtt <= 0 || rtt > p99 ||
		p50 <= 0 || p50 > p99 || p99 > p999 || p999 > p9999 || p9999 > elapsed ||
		elapsed < lastDueUS || x[17] <= 0 || x[18] <= 0 {
		return key, 0, values{}, fmt.Errorf("invalid timing or CPU sample")
	}
	// The on-time count determines which nearest ranks can be <= 10 ms.
	for i, divisor := range []int{2, 100, 1000, 10000} {
		rank := int(verified) - int(verified)/divisor
		if (x[12+i] <= float64(10*time.Millisecond/time.Microsecond)) != (int(onTime) >= rank) {
			return key, 0, values{}, fmt.Errorf("on-time count conflicts with percentile")
		}
	}
	return key, int(x[0]) - 1, values{inWindow, verified, onTime, lag, rtt, p99, p999, p9999, x[17], x[18]}, nil
}

type rateMode uint8

const (
	allRates rateMode = iota
	clientRates
	sustainedRates
	pairedRates
	isolatedRates
	readinessRates
	validatorRates
)

func (mode rateMode) levels(round int) []int {
	if mode == readinessRates {
		return rate.ReadinessRates(round)
	}
	if mode == isolatedRates {
		return rate.IsolationRates(round)
	}
	targets := rate.Rates(round)
	return targets[:]
}

// Swap the first participant every round. Reject concatenated sweeps.
func (mode rateMode) checkPairOrder(index, round int, key rateKey, names []string) error {
	levels := mode.levels(round)
	perBuild := len(levels) * len(routes)
	build := (index/perBuild)%2 ^ (round % 2)
	route := index%len(routes) ^ (round / 2)
	if index/(2*perBuild) != round || key.server != names[build] ||
		key.target != levels[index/len(routes)%len(levels)] || key.route != routes[route] {
		return fmt.Errorf("unexpected build, round, route or rate in paired sweep")
	}
	return nil
}

func reportRate(out io.Writer, in io.Reader, mode rateMode) error {
	withIO := mode == isolatedRates || mode == readinessRates || mode == validatorRates
	paired := mode == pairedRates || withIO
	names := servers
	seconds, header := 1, rateHeader
	profile := "Server and client CPU quotas are 2 and 4 cores on one Docker host."
	if mode == sustainedRates || paired {
		seconds = rate.SustainedSeconds
		header = strings.Replace(header, "target_rps", fmt.Sprintf("target_rps_%ds", seconds), 1)
		names = []string{"shanraq readhttp"}
		if withIO {
			header += ",server_cpuset,client_cpuset,server_syscr,server_syscw"
		}
		if mode == pairedRates || mode == readinessRates {
			names = pair.builds
			if mode == readinessRates {
				profile += " Both builds share vCPUs 0–5 with the same load generator."
			}
		} else if mode == validatorRates {
			names = []string{"standard", "frame"}
			profile += " Same monitored readhttp binary, disjoint vCPUs rotated after two rounds. Only the client changes. Standard uses net/http. Frame validates exact readhttp bytes and reuses request bytes. This measures generator sensitivity."
		} else if mode == isolatedRates {
			names = scheduler.builds
			profile += " Shared allows vCPUs 0–5 for both tasks. Split limits the server to two and the generator to four disjoint vCPUs, rotating their placement after round two."
		}
	} else if mode == clientRates {
		names = generator.builds
		profile = "Generator sensitivity only. The same readhttp server gets 2 cores and the client gets 4 or 5 cores on one Docker host."
	}
	r := csv.NewReader(in)
	fields, err := r.Read()
	if err != nil || !slices.Equal(fields, strings.Split(header, ",")) {
		return fmt.Errorf("expected fixed-rate CSV header")
	}
	levels := mode.levels(0)
	slices.Sort(levels)
	data := make(map[rateKey]series)
	ioData := make(map[rateKey]series)
	type load struct {
		server string
		target int
	}
	type outcomes struct{ expired, wokeLate, slow, onTime int }
	totals := make(map[load]outcomes)
	var offered, verified, finished, onTime int
	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		key, round, v, err := parseWindow(row[:24], names, seconds, levels)
		if err != nil {
			return fmt.Errorf("row %d: %w", line, err)
		}
		if paired {
			if err := mode.checkPairOrder(line-2, round, key, names); err != nil {
				return fmt.Errorf("row %d: %w", line, err)
			}
			// parseWindow already checked the ticket counts against the schedule.
			k := load{key.server, key.target}
			t := totals[k]
			expired, _ := strconv.Atoi(row[8])
			t.expired += expired
			t.wokeLate += key.target*seconds - int(v[1]) - expired
			t.slow += int(v[1] - v[2])
			t.onTime += int(v[2])
			totals[k] = t
		}
		if withIO {
			placement := key.server
			if mode == validatorRates {
				placement = "split"
			}
			if mode == readinessRates {
				placement = "shared"
			}
			server, client := rate.CPUSet(placement, round)
			if row[24] != server || row[25] != client {
				return fmt.Errorf("row %d: incorrect CPU mask", line)
			}
			counters := ioData[key]
			for j, field := range row[26:] {
				n, err := strconv.ParseUint(field, 10, 53)
				if err != nil || n == 0 {
					return fmt.Errorf("row %d: invalid I/O delta", line)
				}
				counters[round][j] = float64(n) / v[1]
			}
			if mode == readinessRates || mode == validatorRates {
				// elapsed_us has already been validated by parseWindow.
				elapsed, _ := strconv.ParseFloat(row[16], 64)
				counters[round][2] = v[8] / 100 * elapsed / v[1]
				counters[round][3] = v[9] / 100 * elapsed / v[1]
				counters[round][4], _ = strconv.ParseFloat(row[20], 64)
			}
			ioData[key] = counters
		}
		s := data[key]
		if s[round][1] != 0 {
			return fmt.Errorf("duplicate window in row %d", line)
		}
		s[round] = v
		data[key] = s
		offered += key.target * seconds
		verified += int(v[1])
		finished += int(v[0])
		onTime += int(v[2])
	}
	for _, name := range names {
		for _, target := range levels {
			for _, route := range routes {
				for i, v := range data[rateKey{name, route, target}] {
					if v[1] == 0 {
						return fmt.Errorf("missing %s %s %d round %d", name, route, target, i+1)
					}
				}
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Fixed-rate HTTP arrivals\n\nFour windows of %d s per case, 1,024 warmed connections. %s\n", seconds, profile)
	fmt.Fprintf(&b, "\n%d scheduled, %d verified in the window, %d verified afterwards, %d missed starts, %d verified within 10 ms of schedule.\n", offered, finished, verified-finished, offered-verified, onTime)
	fmt.Fprintln(&b, "\nRows show medians of four per-window statistics, sorted by responses verified per second within the window. Both percentages use all scheduled starts. Lag and round trip are separate p99s. Total latency includes lag and is conditional on a completed request. Times are in ms. CPU is in percent of one core.")
	if paired {
		writeDeadlineChecks(&b, data, levels, names, mode)
		fmt.Fprintln(&b, "\n## Scheduled requests by outcome")
		fmt.Fprintln(&b, "\nCounts span both routes and all four rounds per level. The first two columns of counts are missed starts. A worker can be late because it is still waiting for an earlier response. Completion time starts at the scheduled arrival, including generator lag.")
		fmt.Fprintln(&b, "\n| Target/s | Variant | Expired before dispatch | Woke late | Verified after 10 ms | Verified within 10 ms |")
		fmt.Fprintln(&b, "|---:|---|---:|---:|---:|---:|")
		for _, target := range levels {
			for _, name := range names {
				t := totals[load{name, target}]
				fmt.Fprintf(&b, "| %d | %s | %d | %d | %d | %d |\n", target, name, t.expired, t.wokeLate, t.slow, t.onTime)
			}
		}
		writeRatePairs(&b, data, levels, seconds, names)
	}
	if withIO {
		writeIO(&b, ioData, levels, names, mode)
	}
	if mode == sustainedRates || paired {
		// A median below the threshold can hide entire rounds with misses.
		// Compare integer counts before rounding the displayed percentages.
		fmt.Fprintln(&b, "\n## Consistency across the four rounds")
		fmt.Fprintln(&b, "\nThe 99% check uses all arrivals, including skipped starts. Worst p99 is the largest per-round p99 among verified requests.")
		for _, name := range names {
			if paired {
				fmt.Fprintf(&b, "\n### %s\n", name)
			}
			fmt.Fprintln(&b, "\n| Route | Target/s | Rounds with ≥99% within 10 ms | Worst on-time % | Worst p99 ms |")
			fmt.Fprintln(&b, "|---|---:|---:|---:|---:|")
			for _, target := range levels {
				total := target * seconds
				for _, route := range routes {
					var passed int
					worstCount, worstP99 := total, 0.0
					for _, v := range data[rateKey{name, route, target}] {
						if int(v[2])*100 >= 99*total {
							passed++
						}
						worstCount = min(worstCount, int(v[2]))
						worstP99 = max(worstP99, v[5])
					}
					fmt.Fprintf(&b, "| %s | %d | %d/4 | %.3f | %.3f |\n", route, target, passed, 100*float64(worstCount)/float64(total), worstP99/1000)
				}
			}
		}
	}
	for _, target := range levels {
		for _, route := range routes {
			var rows []summary
			for _, server := range names {
				s := data[rateKey{server, route, target}]
				rows = append(rows, summarize(server, s))
			}
			slices.SortStableFunc(rows, func(a, b summary) int { return cmp.Compare(b.median[0], a.median[0]) })
			fmt.Fprintf(&b, "\n## %s · %d scheduled/s\n\n", route, target)
			firstColumn := "Server"
			if mode == readinessRates {
				firstColumn = "Build"
			} else if mode == clientRates || mode == validatorRates {
				firstColumn = "Generator"
			} else if mode == isolatedRates {
				firstColumn = "Placement"
			}
			fmt.Fprintln(&b, "|", firstColumn, "| Verified/s | Min–max/s | Total incl. drain | Missed % | ≤10 ms % | Lag p99 | RTT p99 | Total p99 | p99.9 | p99.99 | Server CPU | Client CPU |")
			fmt.Fprintln(&b, "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
			for _, row := range rows {
				v := row.median
				t := float64(target * seconds)
				d := float64(seconds)
				fmt.Fprintf(&b, "| %s | %.1f | %.0f–%.0f | %.1f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.1f | %.1f |\n",
					row.server, v[0]/d, row.min/d, row.max/d, v[1], 100*(t-v[1])/t, 100*v[2]/t, v[3]/1e3, v[4]/1e3, v[5]/1e3, v[6]/1e3, v[7]/1e3, v[8], v[9])
			}
		}
	}
	_, err = io.WriteString(out, b.String())
	return err
}

func writeDeadlineChecks(out *strings.Builder, data map[rateKey]series, levels []int, names []string, mode rateMode) {
	const rule = "\nEach cell counts windows with at least 99% of all arrivals verified within 10 ms. Both routes must pass in every round for 8/8."
	if mode == validatorRates {
		fmt.Fprintln(out, "\n## Deadlines by generator")
		fmt.Fprintln(out, rule)
		fmt.Fprintln(out, "\n| Target/s | Standard | Frame |")
		fmt.Fprintln(out, "|---:|---:|---:|")
	} else if mode != isolatedRates {
		fmt.Fprintln(out, "\n## Deadlines by build")
		fmt.Fprintln(out, rule)
		fmt.Fprintln(out, "\n| Target/s | Baseline | Compare |")
		fmt.Fprintln(out, "|---:|---:|---:|")
	} else {
		fmt.Fprintln(out, "\n## CPU placement and deadlines")
		fmt.Fprintln(out, rule+" Compare the two split masks separately as well. The mask changes with round and route order.")
		fmt.Fprintln(out, "\n| Target/s | Shared | Split | Split server 0–1 | Split server 4–5 |")
		fmt.Fprintln(out, "|---:|---:|---:|---:|---:|")
	}
	// Levels arrive in ascending order. Report isolated passes, but never
	// interpolate across a failed level or call a missed start a fast reply.
	var highest, continuous, missed [2]int
	var gap [2]bool
	for _, target := range levels {
		var passed [2][2]int // placement, then pair of rounds
		for _, route := range routes {
			for i, name := range names {
				for round, v := range data[rateKey{name, route, target}] {
					missed[i] += target*rate.SustainedSeconds - int(v[1])
					if int(v[2])*100 >= 99*target*rate.SustainedSeconds {
						passed[i][round/2]++
					}
				}
			}
		}
		for i, counts := range passed {
			if counts[0]+counts[1] != 8 {
				gap[i] = true
				continue
			}
			highest[i] = target
			if !gap[i] {
				continuous[i] = target
			}
		}
		a, b := passed[0], passed[1]
		fmt.Fprintf(out, "| %d | %d/8 | %d/8 |", target, a[0]+a[1], b[0]+b[1])
		if mode == isolatedRates {
			fmt.Fprintf(out, " %d/4 | %d/4 |", b[0], b[1])
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out, "\nThe continuous range starts at the lowest tested rate and stops at the first failure. A dash means no qualifying level. These short windows do not establish long-term capacity.")
	fmt.Fprintln(out, "\n| Variant | Highest 8/8 target/s | Continuous through target/s | Missed starts across all levels |")
	fmt.Fprintln(out, "|---|---:|---:|---:|")
	level := func(n int) string {
		if n == 0 {
			return "—"
		}
		return strconv.Itoa(n)
	}
	for i, name := range names {
		fmt.Fprintf(out, "| %s | %s | %s | %d |\n", name, level(highest[i]), level(continuous[i]), missed[i])
	}
}

func writeRatePairs(out *strings.Builder, data map[rateKey]series, levels []int, seconds int, names []string) {
	// Indices in parseWindow's values, not the input CSV.
	const inWindow, onTime, p99, p9999 = 0, 2, 5, 7
	fmt.Fprintln(out, "\n## Matched readhttp rounds")
	fmt.Fprintf(out, "\nOrder alternates by round. Changes subtract the %s median from the %s median. On-time share uses all arrivals. The final column counts rounds with more responses inside the window, at least as many on time, and no increase in p99 or p99.99.\n", names[0], names[1])
	fmt.Fprintln(out, "\n| Route | Target/s | Verified/s change | On-time change (pp) | p99 change (ms) | p99.99 change (ms) | Rounds meeting all four criteria |")
	fmt.Fprintln(out, "|---|---:|---:|---:|---:|---:|---:|")
	for _, target := range levels {
		for _, route := range routes {
			baseline := data[rateKey{names[0], route, target}]
			candidate := data[rateKey{names[1], route, target}]
			wins := 0
			for i, ref := range baseline {
				v := candidate[i]
				if v[inWindow] > ref[inWindow] && v[onTime] >= ref[onTime] && v[p99] <= ref[p99] && v[p9999] <= ref[p9999] {
					wins++
				}
			}
			x, y := summarize(names[0], baseline).median, summarize(names[1], candidate).median
			fmt.Fprintf(out, "| %s | %d | %+.1f | %+.3f | %+.3f | %+.3f | %d/4 |\n", route, target,
				(y[inWindow]-x[inWindow])/float64(seconds), 100*(y[onTime]-x[onTime])/float64(target*seconds),
				(y[p99]-x[p99])/1000, (y[p9999]-x[p9999])/1000, wins)
		}
	}
}

func writeIO(out *strings.Builder, data map[rateKey]series, levels []int, names []string, mode rateMode) {
	fmt.Fprintln(out, "\n## Server process I/O")
	fmt.Fprintln(out, "\nMedian system calls per verified response including drain. Linux process counters include control traffic and non-socket operations. They cannot identify the reason a read returned.")
	if mode == validatorRates {
		fmt.Fprintln(out, "\nCPU per verified response includes drain. Client GC counts are per window.")
		fmt.Fprintln(out, "\n| Target/s | Route | Generator | Reads/response | Writes/response | Server µs/response | Client µs/response | Client GC |")
		fmt.Fprintln(out, "|---:|---|---|---:|---:|---:|---:|---:|")
	} else if mode == readinessRates {
		fmt.Fprintln(out, "\nServer CPU per response is estimated from CPU percentage and elapsed time through drain. Read and write counters exclude epoll operations.")
		fmt.Fprintln(out, "\n| Target/s | Route | Build | Reads/response | Writes/response | Server CPU µs/response |")
		fmt.Fprintln(out, "|---:|---|---|---:|---:|---:|")
	} else {
		fmt.Fprintln(out, "\n| Target/s | Route | Placement | Reads/response | Writes/response |")
		fmt.Fprintln(out, "|---:|---|---|---:|---:|")
	}
	for _, target := range levels {
		for _, route := range routes {
			for _, name := range names {
				m := summarize(name, data[rateKey{name, route, target}]).median
				fmt.Fprintf(out, "| %d | %s | %s | %.4f | %.4f |", target, route, name, m[0], m[1])
				if mode == validatorRates {
					fmt.Fprintf(out, " %.3f | %.3f | %.1f |", m[2], m[3], m[4])
				} else if mode == readinessRates {
					fmt.Fprintf(out, " %.3f |", m[2])
				}
				fmt.Fprintln(out)
			}
		}
	}
}
