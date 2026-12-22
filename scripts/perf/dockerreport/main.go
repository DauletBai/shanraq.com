// Command dockerreport validates the complete matched Docker matrix and
// writes medians to stdout. It never ranks a partial or failed comparison.
package main

import (
	"bufio"
	"cmp"
	"encoding/csv"
	"flag"
	"fmt"
	"go/version"
	"io"
	"log"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

const header = "round,server,route,connections,requests,req_s,p50_us,p95_us,p99_us,server_cpu_pct,rss_mib,client_cpu_pct,p999_us,server_cpu_us_per_request,errors"

var servers = []string{
	"Echo-v5.5.0", "Gin-v1.12.0", "Fiber-v3.7.0", "Chi-v5.5.0", "Goravel-Gin-v1.18.1",
	"Laravel-Go-v0.3.0", "net/http", "shanraq net/http", "shanraq readhttp", "fasthttp-v1.78.0",
}
var routes = []string{"json", "list"}

type suite struct {
	builds      []string
	connections []string
	requests    string
	postGC      bool
}

var standard = suite{servers, []string{"8", "128"}, "131072", false}
var latency = suite{servers, []string{"1", "2", "4", "8", "16", "32", "64", "128", "256", "512"}, "32768", false}

var pair = suite{[]string{"baseline", "compare"}, []string{"8", "128", "256", "512"}, "131072", false}
var high = suite{servers, pair.connections, pair.requests, false}
var generator = suite{[]string{"client-4", "client-5"}, []string{"256", "512"}, pair.requests, false}
var buffers = suite{[]string{"readall", "reuse"}, scheduler.connections, pair.requests, false}
var scheduler = suite{[]string{"shared", "split"}, []string{"256", "512"}, pair.requests, false}
var tail = suite{pair.builds, []string{"256", "512"}, "524288", false}
var jetPair = suite{[]string{"readhttp", "jethttp"}, tail.connections, tail.requests, false}
var splitTail = suite{[]string{"split-baseline", "split-compare"}, tail.connections, tail.requests, false}
var extreme = suite{pair.builds, []string{"1024"}, tail.requests, false}
var clientGC = suite{[]string{"gc100", "gc200"}, extreme.connections, extreme.requests, false}
var placement = suite{scheduler.builds, extreme.connections, extreme.requests, false}
var scale = suite{servers, extreme.connections, extreme.requests, false}
var toolchain = suite{[]string{"current", "candidate"}, tail.connections, tail.requests, false}
var low = suite{pair.builds, []string{"1", "2", "4", "8"}, latency.requests, false}
var medium = suite{[]string{"medium-baseline", "medium-compare"}, low.connections, low.requests, false}
var idle = suite{[]string{"idle-baseline", "idle-compare"}, []string{"2", "4", "8"}, latency.requests, false}
var retained = suite{pair.builds, []string{"512", "1024"}, pair.requests, true}
var fresh = suite{pair.builds, []string{"8"}, "8192", false}

type scenario struct{ route, workers, server string }
type values [10]float64      // Last column is p99.99 in the 1024-connection tail suites.
type memoryValues [5]float64 // allocated bytes, objects, collections, live heap MiB, stack MiB

type roundCounters struct {
	memory                             memoryValues
	pauseNS                            int64
	serverThrottleUS, clientThrottleUS int64
}
type series [4]values

func (s suite) extremeTail() bool {
	return slices.Equal(s.connections, extreme.connections) && s.requests == extreme.requests
}

func (s suite) csvHeader() string {
	if s.extremeTail() {
		return header + ",p9999_us"
	}
	return header
}

func (s suite) read(in io.Reader) (map[scenario]series, error) {
	r := csv.NewReader(in)
	fields, err := r.Read()
	if err != nil || !slices.Equal(fields, strings.Split(s.csvHeader(), ",")) {
		return nil, fmt.Errorf("expected Docker benchmark CSV header")
	}
	data := make(map[scenario]series)
	for i := 2; ; i++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		key := scenario{row[2], row[3], row[1]}
		round, err := strconv.Atoi(row[0])
		if err != nil || round < 1 || round > 4 ||
			!slices.Contains(s.builds, key.server) || !slices.Contains(routes, key.route) ||
			!slices.Contains(s.connections, key.workers) || row[4] != s.requests || row[14] != "0" {
			return nil, fmt.Errorf("unexpected scenario, sample size or errors in row %d", i)
		}
		rounds := data[key]
		v := &rounds[round-1]
		if v[0] != 0 {
			return nil, fmt.Errorf("duplicate round in row %d", i)
		}
		for j := range v {
			column := 5 + j
			if j == 9 {
				if !s.extremeTail() {
					break
				}
				column++ // Skip the errors field in the original CSV.
			}
			x, err := strconv.ParseFloat(row[column], 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x <= 0 {
				return nil, fmt.Errorf("invalid measurement in row %d", i)
			}
			v[j] = x
		}
		if v[1] > v[2] || v[2] > v[3] || v[3] > v[7] || (s.extremeTail() && v[7] > v[9]) {
			return nil, fmt.Errorf("invalid percentiles in row %d", i)
		}
		// The two CPU columns use the same process-time delta. Allow
		// half a unit of rounding in each of the three CSV fields.
		rate, pct, cost := v[0], v[4], v[8]
		tolerance := 0.005 + (0.005*cost+0.0005*rate+0.005*0.0005)/10000
		if math.Abs(rate*cost/10000-pct) > tolerance {
			return nil, fmt.Errorf("inconsistent CPU time in row %d", i)
		}
		data[key] = rounds
	}
	for _, route := range routes {
		for _, workers := range s.connections {
			for _, server := range s.builds {
				for round, v := range data[scenario{route, workers, server}] {
					if v[0] == 0 {
						return nil, fmt.Errorf("missing %s %s %s round %d", server, route, workers, round+1)
					}
				}
			}
		}
	}
	return data, nil
}

type summary struct {
	server   string
	median   values
	min, max float64
}

func summarize(name string, s series) summary {
	row := summary{server: name}
	for i := range row.median {
		v := []float64{s[0][i], s[1][i], s[2][i], s[3][i]}
		slices.Sort(v)
		row.median[i] = v[1]/2 + v[2]/2
		if i == 0 {
			row.min, row.max = v[0], v[3]
		}
	}
	return row
}

// Keep the CSV compatible with older runs. Require one matching server
// snapshot delta per row before reporting any allocation measurements.
func (s suite) memoryLog(in io.Reader, data map[scenario]series) (map[scenario][4]roundCounters, error) {
	out := make(map[scenario][4]roundCounters)
	count, err := strconv.Atoi(s.requests)
	if err != nil {
		return nil, err
	}
	scan := bufio.NewScanner(in)
	rows := 0
	var hasPauses bool
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "round=") || !strings.Contains(line, " throttled_us ") {
			continue
		}
		// Older paired logs predate pause accounting. Never substitute zero
		// for a missing observation or combine different log formats.
		counters, rawPause, present := strings.Cut(line, " pause_ns=")
		if rows > 0 && present != hasPauses {
			return nil, fmt.Errorf("inconsistent GC pause samples")
		}
		hasPauses = present
		pause := int64(-1)
		if present {
			ns, err := strconv.ParseInt(rawPause, 10, 64)
			if err != nil || ns < 0 {
				return nil, fmt.Errorf("invalid GC pause sample: %s", line)
			}
			pause = ns
		}
		var k scenario
		var round int
		var server, client int64
		var bytes, objects, cycles, live, stacks uint64
		format := "round=%d build=%s route=%s workers=%s throttled_us server=%d client=%d alloc_bytes=%d mallocs=%d gc=%d"
		if strings.Contains(counters, ` build="`) {
			format = strings.Replace(format, "build=%s", "build=%q", 1)
		}
		fields := []any{&round, &k.server, &k.route, &k.workers, &server, &client, &bytes, &objects, &cycles}
		if s.postGC {
			format += " heap_bytes=%d stack_bytes=%d"
			fields = append(fields, &live, &stacks)
		}
		_, err := fmt.Sscanf(counters, format, fields...)
		if _, ok := data[k]; err != nil || !ok || round < 1 || round > 4 || server < -1 || client < -1 || bytes == 0 || objects == 0 {
			return nil, fmt.Errorf("invalid memory sample: %s", line)
		}
		v := out[k]
		if v[round-1].memory[0] != 0 {
			return nil, fmt.Errorf("duplicate memory sample: %s", line)
		}
		if s.postGC && (live == 0 || stacks == 0) {
			return nil, fmt.Errorf("invalid retained memory sample: %s", line)
		}
		v[round-1] = roundCounters{
			memory:  memoryValues{float64(bytes) / float64(count), float64(objects) / float64(count), float64(cycles), float64(live) / (1 << 20), float64(stacks) / (1 << 20)},
			pauseNS: pause, serverThrottleUS: server, clientThrottleUS: client,
		}
		out[k] = v
		rows++
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if rows != len(data)*4 {
		return nil, fmt.Errorf("expected %d memory samples, got %d", len(data)*4, rows)
	}
	return out, nil
}

// The CSV labels describe server roles. Bind them to the versions recorded
// at build time and reject a run in which the client also changed.
func toolchainVersions(r io.Reader) (string, string, error) {
	var current, candidate string
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "toolchain ") {
			continue
		}
		var client string
		if current != "" || len(strings.Fields(line)) != 4 {
			return "", "", fmt.Errorf("invalid or repeated toolchain record")
		}
		_, err := fmt.Sscanf(line, "toolchain current=%s candidate=%s client=%s", &current, &candidate, &client)
		if err != nil || !version.IsValid(current) || !version.IsValid(candidate) || candidate == current || client != current {
			return "", "", fmt.Errorf("invalid toolchain comparison: %s", line)
		}
	}
	if err := scan.Err(); err != nil {
		return "", "", err
	}
	if current == "" {
		return "", "", fmt.Errorf("missing toolchain record")
	}
	return current, candidate, nil
}

func main() {
	validator := flag.Bool("validator", false, "compare response validators on disjoint vCPUs")
	readiness := flag.Bool("readiness", false, "compare readhttp builds at 100–200k arrivals/s with process I/O")
	isolation := flag.Bool("isolation", false, "compare shared and split CPU sets with fixed arrivals")
	steadyPair := flag.Bool("sustained-pair", false, "compare alternating readhttp builds at fixed rates")
	steady := flag.Bool("sustained", false, "compare five-second readhttp arrival windows")
	rateGenerator := flag.Bool("rate-generator", false, "vary client CPU quota at fixed arrival rates")
	fixed := flag.Bool("rate", false, "compare fixed-rate arrivals on 1024 warm connections")
	tc := flag.Bool("toolchain", false, "compare server Go toolchains with a fixed client")
	buf := flag.Bool("buffers", false, "compare client body buffers for readhttp")
	gen := flag.Bool("generator", false, "compare four and five client CPUs for readhttp")
	gc := flag.Bool("clientgc", false, "vary only load generator GOGC at 1024 connections")
	deep := flag.Bool("extreme", false, "compare readhttp builds at 1024 connections")
	pin := flag.Bool("placement", false, "compare CPU placement at 1024 connections")
	all := flag.Bool("scale", false, "compare all adapters at 1024 connections")
	sched := flag.Bool("scheduler", false, "compare shared and separate virtual CPUs for readhttp")
	wide := flag.Bool("high", false, "compare all adapters at 8, 128, 256 and 512 connections")
	full := flag.Bool("latency", false, "require the full latency sweep")
	spare := flag.Bool("idle", false, "keep eight connections open with 2, 4 or 8 active")
	midsize := flag.Bool("medium", false, "compare readhttp with a 16,392-byte JSON list")
	small := flag.Bool("low", false, "compare readhttp at 1 to 8 connections")
	jet := flag.Bool("jethttp", false, "compare ReadHTTP and JetHTTP with scheduler samples")
	split := flag.Bool("split-tail", false, "compare readhttp builds on disjoint vCPUs with exact frame verification")
	long := flag.Bool("tail", false, "compare longer readhttp runs at 256 and 512 connections")
	paired := flag.Bool("pair", false, "compare readhttp builds")
	held := flag.Bool("retained", false, "measure memory on open connections after collection")
	cold := flag.Bool("fresh", false, "compare one request per TCP connection")
	memory := flag.String("memory-log", "", "include server allocation counters from this run's build log")
	var gain int
	flag.Func("min-gain", "score primary metrics at 5 or 10 percent gain (80% target, 70% review, no primary or guard regressions)", func(raw string) error {
		if raw != "5" && raw != "10" {
			return fmt.Errorf("expected 5 or 10")
		}
		gain, _ = strconv.Atoi(raw)
		return nil
	})
	flag.Parse()
	isolatedPair := *split || *jet
	comparison := isolatedPair || *deep || *long || *spare || *small || *midsize || *held || *paired || *cold
	if gain != 0 && (!comparison || *memory == "" || flag.NArg() != 0) {
		log.Fatal("-min-gain requires a paired build suite, -memory-log and CSV on stdin")
	}
	s := standard
	selected := 0
	for _, enabled := range []bool{*jet, *split, *validator, *readiness, *isolation, *steadyPair, *steady, *rateGenerator, *fixed, *gc, *deep, *pin, *all, *tc, *gen, *buf, *sched, *long, *wide, *spare, *small, *midsize, *held, *paired, *full, *cold} {
		if enabled {
			selected++
		}
	}
	if selected > 1 {
		log.Fatal("choose only one suite")
	}
	if *fixed || *rateGenerator || *steady || *steadyPair || *isolation || *readiness || *validator {
		mode := allRates
		if *validator {
			mode = validatorRates
		} else if *readiness {
			mode = readinessRates
		} else if *isolation {
			mode = isolatedRates
		} else if *rateGenerator {
			mode = clientRates
		} else if *steadyPair {
			mode = pairedRates
		} else if *steady {
			mode = sustainedRates
		}
		if err := reportRate(os.Stdout, os.Stdin, mode); err != nil {
			log.Fatal(err)
		}
		return
	}
	diagnostic := *gc || *deep || *pin || *buf || *sched || *gen || *tc
	if diagnostic {
		if *memory == "" {
			log.Fatal("scheduler diagnostics require -memory-log")
		}
		s = scheduler
		if *gc {
			s = clientGC
		} else if *deep {
			s = extreme
		} else if *pin {
			s = placement
		} else if *buf {
			s = buffers
		} else if *gen {
			s = generator
		} else if *tc {
			s = toolchain
		}
	} else if *held {
		if *memory == "" {
			log.Fatal("retained requires -memory-log")
		}
		s = retained
	} else if *spare {
		s = idle
	} else if *midsize {
		s = medium
	} else if *small {
		s = low
	} else if *cold {
		s = fresh
	} else if isolatedPair {
		if *memory == "" {
			log.Fatal("isolated comparison requires -memory-log for CPU placement checks")
		}
		s = splitTail
		if *jet {
			s = jetPair
		}
	} else if *long {
		s = tail
	} else if *paired {
		s = pair
	} else if *all {
		s = scale
	} else if *wide {
		s = high
	} else if *full {
		s = latency
	}
	data, err := s.read(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	var changes map[scenario][4]variation
	var waitsByRound map[scenario][4]waitPair
	var clientSamples map[scenario][4]clientMemory
	var current, candidate string
	var heap map[scenario][4]roundCounters
	var control bool
	if *memory != "" {
		f, err := os.Open(*memory)
		if err != nil {
			log.Fatal(err)
		}
		heap, err = s.memoryLog(f, data)
		if err == nil && isolatedPair {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				err = s.checkSplitLog(f)
			}
			if err == nil {
				if _, err = f.Seek(0, io.SeekStart); err == nil {
					control, err = identicalBuilds(f)
				}
			}
		}
		if err == nil && (diagnostic || *jet) {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				waitsByRound, err = readWaits(f, data)
			}
		}
		if err == nil && *jet {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				count, _ := strconv.Atoi(s.requests)
				changes, err = readVariation(f, data, count)
			}
		}
		if err == nil && (*buf || *gc) {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				clientSamples, err = readClientMemory(f, data)
			}
		}
		if err == nil && *tc {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				current, candidate, err = toolchainVersions(f)
			}
		}
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}
	if control && *jet {
		log.Fatal("expected separate ReadHTTP and JetHTTP builds")
	}
	if control {
		if gain != 0 {
			log.Fatal("identical binaries cannot be scored for release")
		}
		fmt.Println("A/A control — both server binaries are identical. Differences measure run-to-run variation.")
	}
	if gain != 0 {
		if err := s.checkGain(os.Stdout, data, heap, gain); err != nil {
			log.Fatal(err)
		}
		return
	}
	if s.extremeTail() {
		fmt.Println("1,024 persistent connections, 524,288 timed requests per round. Each nearest-rank p99.99 has 53 observations at or above its rank. No forced GC.")
	}
	if diagnostic || *jet {
		if *jet {
			fmt.Println("Shanraq readhttp and Shanraq jethttp on one Docker host. Disjoint vCPUs, monitored HTTP/1.1, exact response checks. JetHTTP uses a native parser and a closed set of bounded JSON routes. Tail spread includes both endpoints and transport.")
		} else if *gc {
			fmt.Println("The readhttp server is unchanged. Only the load generator's GOGC changes from 100 to 200.")
		} else if *deep {
			fmt.Println("Two readhttp builds on one Docker host with the same load generator and CPU quotas.")
		} else if *tc {
			fmt.Printf("Shanraq readhttp, same sources. Current server and fixed client: %s. Candidate server: %s.\n", current, candidate)
		} else if *buf {
			fmt.Println("Identical readhttp server. Only the load generator changes from io.ReadAll to one response buffer per connection.")
		} else if *gen {
			fmt.Println("Shanraq readhttp on one Docker host. The server has two CPUs. Client quota and GOMAXPROCS change together from four to five.")
		} else {
			fmt.Println("Shanraq readhttp on one Docker host. Shared uses CPU quotas only. Split adds disjoint CPU sets.")
		}
		fmt.Println("Runnable waits are sampled by Go. Slow counts include buckets starting at 1 ms or more. Maxima are bucket lower bounds. Throttling and server GC pauses are batch totals. A dash means unavailable. These observations do not identify the cause of a particular request delay.")
	} else if *cold {
		fmt.Println("One new TCP connection per request, including dial and client close. Only nine observations at or above p99.9 per round.")
	} else if *held {
		fmt.Println("Live Go heap and stacks sampled with sockets open after two forced collections outside each timed interval.")
	} else if *spare {
		fmt.Println("Eight open HTTP/1.1 sockets. Counts below refer to active connections. Idle sockets are checked before and after timing.")
	} else if *midsize {
		fmt.Println("Persistent HTTP/1.1 connections. One outstanding request per socket. The json control is 11 bytes. The list is 16,392 bytes.")
	} else if *split {
		fmt.Println("Readhttp only. Persistent HTTP/1.1 with exact frame validation, one outstanding request per socket. Disjoint server and client vCPUs on one Docker host.")
	} else if *paired || *small || *wide || *long {
		fmt.Println("Persistent HTTP/1.1 connections. One outstanding request per socket.")
	}
	fmt.Println("Four rounds per scenario. Medians of per-round metrics. CPU uses 100% per core. RSS sampled at the end of each timed interval.")
	for _, route := range routes {
		for _, workers := range s.connections {
			var rows []summary
			for _, name := range s.builds {
				rows = append(rows, summarize(name, data[scenario{route, workers, name}]))
			}
			if !comparison && !diagnostic {
				slices.SortStableFunc(rows, func(a, b summary) int { return cmp.Compare(b.median[0], a.median[0]) })
			}
			fmt.Printf("\n### %s · %s connections\n\n", route, workers)
			fmt.Println("| Server | req/s | min–max req/s | p50 µs | p95 µs | p99 µs | p99.9 µs | CPU µs/req | CPU % | RSS MiB | Client CPU % |")
			fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
			for _, r := range rows {
				v := r.median
				fmt.Printf("| %s | %.0f | %.0f–%.0f | %.1f | %.1f | %.1f | %.1f | %.2f | %.1f | %.1f | %.1f |\n", displayName(r.server), v[0], r.min, r.max, v[1], v[2], v[3], v[7], v[8], v[4], v[5], v[6])
			}
			if s.extremeTail() {
				fmt.Println("\n| Server | p99.99 median µs | Round 1 µs | Round 2 µs | Round 3 µs | Round 4 µs |")
				fmt.Println("|---|---:|---:|---:|---:|---:|")
				for _, row := range rows {
					t := data[scenario{route, workers, row.server}]
					fmt.Printf("| %s | %.1f | %.1f | %.1f | %.1f | %.1f |\n", row.server, row.median[9], t[0][9], t[1][9], t[2][9], t[3][9])
				}
			}
			if comparison {
				change := func(i int) float64 { return 100 * (rows[1].median[i]/rows[0].median[i] - 1) }
				fmt.Printf("\nChange from baseline: req/s %+.2f%%, server CPU/req %+.2f%%, p99 %+.2f%%, p99.9 %+.2f%%.\n",
					change(0), change(8), change(3), change(7))
			}
			if isolatedPair {
				printTailPairs(os.Stdout, data[scenario{route, workers, s.builds[0]}], data[scenario{route, workers, s.builds[1]}])
			}
			if *jet {
				fmt.Println("\n| Server | Round | Mean absolute RTT change µs | p99.9 − p50 ms | syscr/req | syscw/req |")
				fmt.Println("|---|---:|---:|---:|---:|---:|")
				for _, name := range s.builds {
					k := scenario{route, workers, name}
					for i, v := range data[k] {
						c := changes[k][i]
						fmt.Printf("| %s | %d | %.2f | %.3f | %.4f | %.4f |\n", displayName(name), i+1, c.deltaUS, (v[7]-v[1])/1e3, c.reads, c.writes)
					}
				}
			}
			if (*paired || *long || *split) && heap != nil {
				fmt.Println("\n| Build | Round | p99 ms | p99.9 ms | Server throttled µs | Client throttled µs | Server GC pause µs |")
				fmt.Println("|---|---:|---:|---:|---:|---:|---:|")
				for _, name := range s.builds {
					k := scenario{route, workers, name}
					printTailRounds(os.Stdout, name, data[k], heap[k])
				}
			}
			if diagnostic || *jet {
				fmt.Println("\n| Configuration | Round | HTTP p99.9 ms | Server slow/samples | Server max ≥ ms | Client slow/samples | Client max ≥ ms | Server throttled µs | Client throttled µs | Server GC pause µs |")
				fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
				for _, name := range s.builds {
					k := scenario{route, workers, name}
					printWaits(os.Stdout, k, data[k], waitsByRound[k], heap[k])
				}
			}
			if *buf || *gc {
				n, err := strconv.Atoi(s.requests)
				if err != nil {
					log.Fatal(err)
				}
				fmt.Println("\n| Client | Round | Client B/req | Client allocs/req | Client GC cycles |")
				fmt.Println("|---|---:|---:|---:|---:|")
				for _, name := range s.builds {
					for i, c := range clientSamples[scenario{route, workers, name}] {
						fmt.Printf("| %s | %d | %.2f | %.4f | %d |\n", name, i+1, float64(c.bytes)/float64(n), float64(c.allocations)/float64(n), c.cycles)
					}
				}
			}
			if heap != nil {
				titles, separator := "", ""
				if *held {
					titles, separator = " Live heap MiB | Stacks MiB |", "---:|---:|"
				}
				fmt.Println("\n| Server | Allocated B/req | Allocs/req | GC cycles/round | GC pause µs (4 rounds total) |" + titles)
				fmt.Println("|---|---:|---:|---:|---:|" + separator)
				for _, row := range rows {
					v := heap[scenario{route, workers, row.server}]
					var med memoryValues
					for i := range med {
						a := []float64{v[0].memory[i], v[1].memory[i], v[2].memory[i], v[3].memory[i]}
						slices.Sort(a)
						med[i] = (a[1] + a[2]) / 2
					}
					fmt.Printf("| %s | %.2f | %.4f | %.1f |", displayName(row.server), med[0], med[1], med[2])
					if v[0].pauseNS < 0 {
						fmt.Print(" — |")
					} else {
						var totalNS float64
						for _, c := range v {
							totalNS += float64(c.pauseNS)
						}
						fmt.Printf(" %.1f |", totalNS/1e3)
					}
					if *held {
						fmt.Printf(" %.2f | %.2f |", med[3], med[4])
					}
					fmt.Println()
				}
			}
		}
	}
}
