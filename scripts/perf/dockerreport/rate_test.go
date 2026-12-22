package main

import (
	"fmt"
	"strings"
	"testing"

	"shanraq.com/scripts/perf/rate"
)

func rateFixture(names []string) string {
	var b strings.Builder
	fmt.Fprintln(&b, rateHeader)
	for round := 1; round <= 4; round++ {
		for _, name := range names {
			for _, target := range rate.Rates(round - 1) {
				for _, route := range routes {
					fmt.Fprintf(&b, "%d,%s,%s,1024,%d,%d,%d,%d,7,3,50,900,500,1000,2000,3000,1005000,150,240,8,5,-1,0,0\n",
						round, name, route, target, target-10, target-10-round, target-10)
				}
			}
		}
	}
	return b.String()
}

func TestReportRate(t *testing.T) {
	var out strings.Builder
	if err := reportRate(&out, strings.NewReader(rateFixture(servers)), allRates); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"80000000 scheduled, 79996000 verified in the window, 800 verified afterwards, 3200 missed starts",
		"| shanraq readhttp | 99987.5 | 99986–99989 | 99990.0 | 0.010 | 99.990 | 0.050 | 0.900 | 1.000 | 2.000 | 3.000 |",
	} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("missing %q", text)
		}
	}
}

func TestRateRejectsBadMatrix(t *testing.T) {
	input := rateFixture(servers)
	rows := strings.Split(strings.TrimSpace(input), "\n")
	for name, bad := range map[string]string{
		"header":    strings.Replace(input, "target_rps", "req_s", 1),
		"missing":   strings.Join(rows[:len(rows)-1], "\n"),
		"duplicate": input + rows[1],
		"on-time":   strings.Replace(input, ",99990,7,3,", ",0,7,3,", 1),
		"budget":    strings.Replace(input, ",7,3,", ",6,3,", 1),
		"errors":    strings.Replace(input, ",-1,0,0\n", ",-1,0,1\n", 1),
		"timing":    strings.Replace(input, ",900,", ",1100,", 1),
		"lag":       strings.Replace(input, ",50,", ",10000,", 1),
		"nan":       strings.Replace(input, ",150,", ",NaN,", 1),
		"elapsed":   strings.Replace(input, ",1005000,", ",800000,", 1),
		"count":     strings.Replace(input, ",99989,", ",99991,", 1),
		"workers":   strings.Replace(input, ",1024,", ",512,", 1),
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := reportRate(&out, strings.NewReader(bad), allRates); err == nil || out.Len() != 0 {
				t.Fatalf("err=%v output=%d bytes", err, out.Len())
			}
		})
	}
}

func TestRateGeneratorSeparate(t *testing.T) {
	var out strings.Builder
	input := rateFixture(generator.builds)
	if err := reportRate(&out, strings.NewReader(input), allRates); err == nil || out.Len() != 0 {
		t.Fatal("generator comparison accepted as framework ranking")
	}
	if err := reportRate(&out, strings.NewReader(input), clientRates); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "16000000 scheduled") || !strings.Contains(out.String(), "Generator sensitivity only") {
		t.Fatal("missing diagnostic label or count")
	}
}

func TestSustainedWindowUnits(t *testing.T) {
	var b, out strings.Builder
	header := strings.Replace(rateHeader, "target_rps", "target_rps_5s", 1)
	fmt.Fprintln(&b, header)
	for round := 1; round <= 4; round++ {
		for _, target := range rate.Rates(round - 1) {
			n := target * rate.SustainedSeconds
			for _, route := range routes {
				fmt.Fprintf(&b, "%d,shanraq readhttp,%s,1024,%d,%d,%d,%d,7,3,50,900,500,1000,2000,3000,5005000,150,240,8,5,-1,0,0\n",
					round, route, target, n-10, n-15, n-10)
			}
		}
	}
	if err := reportRate(&out, strings.NewReader(b.String()), sustainedRates); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"40000000 scheduled", "99997.0 | 99997–99997 | 499990.0 | 0.002 | 99.998"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	// Keep every verified request fast but skip 2% of starts in one
	// window. Its conditional p99 passes while the offered workload fails.
	partial := strings.Replace(b.String(), "499990,499985,499990,7,3", "490000,489995,490000,9997,3", 1)
	out.Reset()
	if err := reportRate(&out, strings.NewReader(partial), sustainedRates); err != nil || !strings.Contains(out.String(), "| json | 100000 | 3/4 | 98.000 | 1.000 |") {
		t.Fatalf("missing skipped starts in reliability check: %v", err)
	}
	for _, bad := range []string{strings.Replace(b.String(), header, rateHeader, 1), strings.Replace(b.String(), "5005000", "1005000", 1), strings.Replace(b.String(), "499990", "99990", 1)} {
		out.Reset()
		if err := reportRate(&out, strings.NewReader(bad), sustainedRates); err == nil || out.Len() != 0 {
			t.Fatal("accepted invalid five-second input")
		}
	}
}

func TestSustainedPair(t *testing.T) {
	var b, out strings.Builder
	fmt.Fprintln(&b, strings.Replace(rateHeader, "target_rps", "target_rps_5s", 1))
	for round := range 4 {
		builds := []string{"baseline", "compare"}
		if round == 1 || round == 3 {
			builds = []string{"compare", "baseline"}
		}
		order := []string{"json", "list"}
		if round >= 2 {
			order = []string{"list", "json"}
		}
		for _, build := range builds {
			for _, target := range rate.Rates(round) {
				n := target * rate.SustainedSeconds
				for _, route := range order {
					in, onTime, tail := n-100, n-30, 3000
					if build == "compare" {
						in += 50
						if round == 1 {
							onTime--
						}
						if round == 2 {
							tail++
						}
					}
					fmt.Fprintf(&b, "%d,%s,%s,1024,%d,%d,%d,%d,0,0,50,900,500,1000,2000,%d,5005000,150,240,8,5,-1,0,0\n",
						round+1, build, route, target, n, in, onTime, tail)
				}
			}
		}
	}
	input := b.String()
	if err := reportRate(&out, strings.NewReader(input), pairedRates); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"80000000 scheduled", "## Deadlines by build", "### baseline\n", "### compare\n", "| json | 100000 | +10.0 | +0.000 | +0.000 | +0.000 | 2/4 |"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
	partial := strings.Replace(input, ",500000,499900,499970,0,0,", ",499990,499900,499970,7,3,", 1)
	out.Reset()
	if err := reportRate(&out, strings.NewReader(partial), pairedRates); err != nil ||
		!strings.Contains(out.String(), "| 100000 | baseline | 7 | 3 | 230 | 3999760 |") {
		t.Fatalf("missed starts counted as slow responses: %v\n%s", err, out.String())
	}
	for _, bad := range []string{
		strings.Replace(input, ",baseline,", ",compare,", 1),
		strings.Replace(input, ",json,", ",list,", 1),
		input[:strings.LastIndex(strings.TrimSpace(input), "\n")+1],
		strings.Replace(input, "target_rps_5s", "target_rps", 1),
	} {
		out.Reset()
		if err := reportRate(&out, strings.NewReader(bad), pairedRates); err == nil || out.Len() != 0 {
			t.Fatal("accepted incorrect paired series")
		}
	}
}

func ioFixture(mode rateMode) string {
	var b strings.Builder
	fmt.Fprintln(&b, strings.Replace(rateHeader, "target_rps", "target_rps_5s", 1)+",server_cpuset,client_cpuset,server_syscr,server_syscw")
	for round := range 4 {
		placements := [2]string{"shared", "split"}
		if mode == readinessRates {
			placements = [2]string{"baseline", "compare"}
		} else if mode == validatorRates {
			placements = [2]string{"standard", "frame"}
		}
		if round%2 == 1 {
			placements[0], placements[1] = placements[1], placements[0]
		}
		order := []string{"json", "list"}
		if round >= 2 {
			order = []string{"list", "json"}
		}
		for _, placement := range placements {
			server, client := "0-5", "0-5"
			if mode == isolatedRates {
				server, client = rate.CPUSet(placement, round)
			} else if mode == validatorRates {
				server, client = rate.CPUSet("split", round)
			}
			for _, target := range mode.levels(round) {
				n := target * rate.SustainedSeconds
				for _, route := range order {
					fmt.Fprintf(&b, "%d,%s,%s,1024,%d,%d,%d,%d,0,0,50,900,500,1000,2000,3000,5005000,150,240,8,5,-1,0,0,%s,%s,%d,%d\n",
						round+1, placement, route, target, n, n-500, n, server, client, n*2, n)
				}
			}
		}
	}
	return b.String()
}

func TestIsolation(t *testing.T) {
	var out strings.Builder
	input := ioFixture(isolatedRates)
	if err := reportRate(&out, strings.NewReader(input), isolatedRates); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"154000000 scheduled", "56000 verified afterwards", "Placement | Verified/s",
		"| 200000 | json | shared | 2.0000 | 1.0000 |",
		"| 350000 | list | split | 2.0000 | 1.0000 |",
		"| 200000 | 8/8 | 8/8 | 4/4 | 4/4 |",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
	// Miss just over 1% of starts in one split window despite a fast p99.
	partial := strings.Replace(input, "1,split,json,1024,200000,1000000,999500,1000000,0,0,",
		"1,split,json,1024,200000,989999,989499,989999,10001,0,", 1)
	out.Reset()
	if err := reportRate(&out, strings.NewReader(partial), isolatedRates); err != nil || !strings.Contains(out.String(), "| 200000 | 8/8 | 7/8 | 3/4 | 4/4 |") {
		t.Fatalf("incorrect per-mask check: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(input, "0-1,2-5", "0-1,1-4", 1),
		strings.Replace(input, "4-5,0-3", "0-1,2-5", 1),
		strings.Replace(input, "0-5,0-5,2000000", "0-5,0-5,0", 1),
		strings.Replace(input, ",2000000,1000000\n", ",2000000,1.5\n", 1),
		strings.Replace(input, ",shared,", ",split,", 1),
		input[:strings.LastIndex(strings.TrimSpace(input), "\n")+1],
	} {
		out.Reset()
		if err := reportRate(&out, strings.NewReader(bad), isolatedRates); err == nil || out.Len() != 0 {
			t.Fatal("accepted invalid isolation series")
		}
	}
}

func TestReadiness(t *testing.T) {
	var out strings.Builder
	input := ioFixture(readinessRates)
	if err := reportRate(&out, strings.NewReader(input), readinessRates); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"60000000 scheduled", "40000 verified afterwards", "Build | Verified/s",
		"| 100000 | json | baseline | 2.0000 | 1.0000 | 15.015 |",
		"| 125000 | list | compare | 2.0000 | 1.0000 | 12.012 |",
		"| 200000 | 8/8 | 8/8 |\n",
		"| json | 125000 | +0.0 | +0.000 | +0.000 | +0.000 | 0/4 |",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{
		strings.Replace(input, "0-5,0-5", "0-1,2-5", 1),
		strings.Replace(input, "1,compare", "1,baseline", 1),
		strings.Replace(input, "1,baseline,json", "1,baseline,list", 1),
		strings.Replace(input, "0-5,0-5,1000000", "0-5,0-5,0", 1),
		input[:strings.LastIndex(strings.TrimSpace(input), "\n")+1],
		ioFixture(isolatedRates),
	} {
		out.Reset()
		if err := reportRate(&out, strings.NewReader(bad), readinessRates); err == nil || out.Len() != 0 {
			t.Fatal("accepted incorrect readiness series")
		}
	}
}

func TestDeadlineRange(t *testing.T) {
	levels := []int{100000, 200000, 300000}
	data := make(map[rateKey]series)
	for _, name := range pair.builds {
		for _, route := range routes {
			for _, target := range levels {
				n := target * rate.SustainedSeconds
				var windows series
				for i := range windows {
					windows[i][1] = float64(n)
					windows[i][2] = float64(n * 99 / 100)
				}
				if route == "list" && (name == "compare" || target == 200000) {
					windows[3][1]--
					windows[3][2]-- // one short of the threshold even though the display rounds to 99%
				}
				data[rateKey{name, route, target}] = windows
			}
		}
	}
	var out strings.Builder
	writeDeadlineChecks(&out, data, levels, pair.builds, pairedRates)
	for _, want := range []string{"| 200000 | 7/8 | 7/8 |", "| baseline | 300000 | 100000 | 1 |", "| compare | — | — | 3 |"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
}

func TestValidatorRates(t *testing.T) {
	input := ioFixture(validatorRates)
	var out strings.Builder
	if err := reportRate(&out, strings.NewReader(input), validatorRates); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"80000000 scheduled", "Deadlines by generator", "| 100000 | 8/8 | 8/8 |", "| 100000 | json | frame | 2.0000 | 1.0000 | 15.015 | 24.024 | 5.0 |", "Generator | Verified/s"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{
		strings.Replace(input, ",0-1,2-5,", ",0-1,0-3,", 1),
		strings.Replace(input, ",4-5,0-3,", ",0-1,2-5,", 1),
		strings.Replace(input, ",frame,", ",standard,", 1),
	} {
		out.Reset()
		if err := reportRate(&out, strings.NewReader(bad), validatorRates); err == nil || out.Len() != 0 {
			t.Fatal("accepted incorrect validator pair")
		}
	}
}
