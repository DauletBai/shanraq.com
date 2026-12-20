// Command dockerreport validates the complete matched Docker matrix and
// writes medians to stdout. It never ranks a partial or failed comparison.
package main

import (
	"cmp"
	"encoding/csv"
	"flag"
	"fmt"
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
	connections []string
	requests    string
}

var standard = suite{[]string{"8", "128"}, "131072"}
var latency = suite{[]string{"1", "2", "4", "8", "16", "32", "64", "128", "256", "512"}, "32768"}

type scenario struct{ route, workers, server string }
type values [9]float64
type series [4]values

func (s suite) read(in io.Reader) (map[scenario]series, error) {
	r := csv.NewReader(in)
	fields, err := r.Read()
	if err != nil || !slices.Equal(fields, strings.Split(header, ",")) {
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
			!slices.Contains(servers, key.server) || !slices.Contains(routes, key.route) ||
			!slices.Contains(s.connections, key.workers) || row[4] != s.requests || row[14] != "0" {
			return nil, fmt.Errorf("unexpected scenario, sample size or errors in row %d", i)
		}
		rounds := data[key]
		v := &rounds[round-1]
		if v[0] != 0 {
			return nil, fmt.Errorf("duplicate round in row %d", i)
		}
		for j := range v {
			x, err := strconv.ParseFloat(row[5+j], 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x <= 0 {
				return nil, fmt.Errorf("invalid measurement in row %d", i)
			}
			v[j] = x
		}
		if v[1] > v[2] || v[2] > v[3] || v[3] > v[7] {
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
			for _, server := range servers {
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

func main() {
	full := flag.Bool("latency", false, "require the full latency sweep")
	flag.Parse()
	s := standard
	if *full {
		s = latency
	}
	data, err := s.read(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Four rounds per scenario. Medians of per-round metrics. CPU uses 100% per core. RSS sampled at the end of each timed interval.")
	for _, route := range routes {
		for _, workers := range s.connections {
			var rows []summary
			for _, name := range servers {
				rows = append(rows, summarize(name, data[scenario{route, workers, name}]))
			}
			slices.SortStableFunc(rows, func(a, b summary) int { return cmp.Compare(b.median[0], a.median[0]) })
			fmt.Printf("\n### %s · %s connections\n\n", route, workers)
			fmt.Println("| Server | req/s | min–max req/s | p50 µs | p95 µs | p99 µs | p99.9 µs | CPU µs/req | CPU % | RSS MiB | Client CPU % |")
			fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
			for _, r := range rows {
				v := r.median
				fmt.Printf("| %s | %.0f | %.0f–%.0f | %.1f | %.1f | %.1f | %.1f | %.2f | %.1f | %.1f | %.1f |\n", r.server, v[0], r.min, r.max, v[1], v[2], v[3], v[7], v[8], v[4], v[5], v[6])
			}
		}
	}
}
