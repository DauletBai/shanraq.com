package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestToolchainVersions(t *testing.T) {
	const valid = "toolchain current=go1.27.5 candidate=go1.28rc1 client=go1.27.5\n"
	a, b, err := toolchainVersions(strings.NewReader("build output\n" + valid))
	if err != nil || a != "go1.27.5" || b != "go1.28rc1" {
		t.Fatal(a, b, err)
	}
	for _, bad := range []string{"", valid + valid,
		strings.Replace(valid, "client=go1.27.5", "client=go1.28rc1", 1),
		strings.Replace(valid, "go1.28rc1", "go1.27.5", 1),
		strings.Replace(valid, "go1.28rc1", "latest", 1),
	} {
		if _, _, err := toolchainVersions(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted invalid versions %q", bad)
		}
	}
}

func TestCompleteMatrix(t *testing.T) {
	for name, s := range map[string]suite{
		"clientgc": clientGC, "extreme": extreme, "placement": placement, "scale": scale,
		"standard": standard, "high": high, "scheduler": scheduler, "generator": generator,
		"buffers": buffers, "toolchain": toolchain, "latency": latency, "pair": pair,
		"tail": tail, "split-tail": splitTail, "jethttp": jetPair, "low": low, "medium": medium, "idle": idle, "fresh": fresh, "retained": retained,
	} {
		t.Run(name, func(t *testing.T) { checkMatrix(t, name, s) })
	}
}

func checkMatrix(t *testing.T, name string, s suite) {
	var b strings.Builder
	fmt.Fprintln(&b, s.csvHeader())
	extra := ""
	if s.extremeTail() {
		extra = ",5"
	}
	for _, name := range s.builds {
		for _, route := range routes {
			for _, n := range s.connections {
				for i, rate := range []int{400, 100, 250, 150} {
					fmt.Fprintf(&b, "%d,%s,%s,%s,%s,%d,1,2,3,%.2f,45,350,4,8.5,0%s\n", i+1, name, route, n, s.requests, rate, float64(rate)*8.5/10000, extra)
				}
			}
		}
	}
	csv := b.String()
	other := standard
	if name == "standard" {
		// A normal report lacks the 256- and 512-connection scenarios.
		other = high
	}
	if _, err := other.read(strings.NewReader(csv)); err == nil {
		t.Fatal("accepted the other suite")
	}

	if s.builds[0] == "medium-baseline" {
		if _, err := low.read(strings.NewReader(csv)); err == nil {
			t.Fatal("accepted the medium workload as a short response run")
		}
	}
	data, err := s.read(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != len(s.builds)*len(routes)*len(s.connections) {
		t.Fatalf("unexpected scenario count, got %d", len(data))
	}
	row := summarize(s.builds[0], data[scenario{"json", s.connections[0], s.builds[0]}])
	if row.min != 100 || row.max != 400 || row.median[0] != 200 || row.median[7] != 4 || row.median[8] != 8.5 {
		t.Fatal(row)
	}
	if s.extremeTail() {
		if row.median[9] != 5 {
			t.Fatal(row)
		}
		for _, bad := range []string{"", ",NaN", ",+Inf", ",3"} {
			if _, err := s.read(strings.NewReader(strings.Replace(csv, ",5\n", bad+"\n", 1))); err == nil {
				t.Fatalf("accepted bad p99.99 %q", bad)
			}
		}
	}
	_, body, _ := strings.Cut(csv, "\n")
	first, rest, _ := strings.Cut(body, "\n")
	for label, txt := range map[string]string{
		"partial":        s.csvHeader() + "\n" + rest,
		"duplicate":      csv + first + "\n",
		"missing server": strings.Replace(csv, s.builds[0], "unknown", 1),
		"error":          strings.Replace(csv, ",8.5,0", ",8.5,1", 1),
		"requests":       strings.Replace(csv, ","+s.requests+",", ",100,", 1),
		"nan":            strings.Replace(csv, ",400,", ",NaN,", 1),
		"tail":           strings.Replace(csv, ",350,4,", ",350,2,", 1),
		"cpu":            strings.Replace(csv, ",8.5,0", ",0,0", 1),
		"cpu units":      strings.Replace(csv, ",8.5,0", ",8500,0", 1),
		"percentiles":    strings.Replace(csv, ",1,2,3,", ",1,3,2,", 1),
	} {
		if _, err := s.read(strings.NewReader(txt)); err == nil {
			t.Errorf("accepted %s", label)
		}
	}
}

func TestMemoryLog(t *testing.T) {
	key := scenario{"json", "8", "baseline"}
	data := map[scenario]series{key: {}}
	var b, pauses strings.Builder
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "round=%d server=Shanraq build=baseline\n", i)
		line := fmt.Sprintf("round=%d build=baseline route=json workers=8 throttled_us server=-1 client=0 alloc_bytes=16384 mallocs=512 gc=%d", i, i-1)
		fmt.Fprintln(&b, line)
		fmt.Fprintf(&pauses, "%s pause_ns=%d\n", line, (i-1)*20000)
	}
	log := b.String()
	got, err := fresh.memoryLog(strings.NewReader(log), data)
	if err != nil || got[key][0] != (roundCounters{memory: memoryValues{2, 0.0625, 0, 0, 0}, pauseNS: -1, serverThrottleUS: -1}) || got[key][3].memory[2] != 3 {
		t.Fatalf("memory counters %v: %v", got, err)
	}
	withPauses := pauses.String()
	withName := strings.ReplaceAll(withPauses, "build=baseline", `build="shanraq readhttp"`)
	highKey := scenario{"json", "8", "shanraq readhttp"}
	if _, err := high.memoryLog(strings.NewReader(withName), map[scenario]series{highKey: {}}); err != nil {
		t.Fatalf("quoted build name: %v", err)
	}
	got, err = fresh.memoryLog(strings.NewReader(withPauses), data)
	if err != nil || got[key][0].pauseNS != 0 || got[key][2].pauseNS != 40000 {
		t.Fatalf("pause counters %v: %v", got, err)
	}
	for _, bad := range []string{
		"", log + log,
		strings.Replace(withPauses, " pause_ns=0", "", 1),
		strings.Replace(withPauses, "pause_ns=0", "pause_ns=-1", 1),
		strings.Replace(log, "workers=8", "workers=128", 1),
		strings.Replace(log, "server=-1", "server=-2", 1),
		strings.Replace(log, "client=0", "client=-3", 1),
		strings.Replace(log, "mallocs=512", "mallocs=-1", 1),
		strings.Replace(log, "gc=2", "", 1),
	} {
		if _, err := fresh.memoryLog(strings.NewReader(bad), data); err == nil {
			t.Fatal("accepted invalid memory log")
		}
	}
}

func TestRetainedMemoryLog(t *testing.T) {
	key := scenario{"list", "1024", "compare"}
	data := map[scenario]series{key: {}}
	var b strings.Builder
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "round=%d build=compare route=list workers=1024 throttled_us server=0 client=0 alloc_bytes=131072 mallocs=8192 gc=0 heap_bytes=10485760 stack_bytes=8388608 pause_ns=0\n", i)
	}
	log := b.String()
	got, err := retained.memoryLog(strings.NewReader(log), data)
	if err != nil || got[key][2].memory != (memoryValues{1, 0.0625, 0, 10, 8}) {
		t.Fatalf("retained memory %v: %v", got, err)
	}
	for _, field := range []string{"heap_bytes=10485760", "stack_bytes=8388608"} {
		name, _, _ := strings.Cut(field, "=")
		for _, bad := range []string{"", name + "=0", name + "=-1", name + "=unknown"} {
			if _, err := retained.memoryLog(strings.NewReader(strings.Replace(log, field, bad, 1)), data); err == nil {
				t.Fatalf("accepted invalid %s field %q", name, bad)
			}
		}
	}
}

func TestSchedulerLog(t *testing.T) {
	k := scenario{"json", "512", "split"}
	data := map[scenario]series{k: {}}
	var log strings.Builder
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&log, "scheduler %d split json 512 100 1 1048576 90 0 8192\n", i)
	}
	valid := log.String()
	got, err := readWaits(strings.NewReader(valid), data)
	if err != nil || got[k][2].server.slow != 1 || got[k][3].client.lowerNS != 8192 {
		t.Fatalf("%+v: %v", got, err)
	}
	for _, bad := range []string{valid + valid, strings.SplitN(valid, "\n", 2)[1], strings.Replace(valid, "split", "other", 1), strings.Replace(valid, "100 1", "100 101", 1), strings.Replace(valid, "90 0", "90 1", 1), strings.Replace(valid, "1048576", "bad", 1)} {
		if _, err := readWaits(strings.NewReader(bad), data); err == nil {
			t.Errorf("accepted invalid scheduler log %s", bad)
		}
	}
}

func TestSchedulerCountersByRound(t *testing.T) {
	key := scenario{"list", "256", "split"}
	var times series
	var log, rows strings.Builder
	for i := 4; i >= 1; i-- {
		times[i-1][7] = float64(1000 * i)
		fmt.Fprintf(&log, "round=%d build=split route=list workers=256 throttled_us server=%d client=%d alloc_bytes=100 mallocs=10 gc=1 pause_ns=%d\n", i, i-2, i*10, i*1234)
	}
	counts, err := scheduler.memoryLog(strings.NewReader(log.String()), map[scenario]series{key: times})
	if err != nil {
		t.Fatal(err)
	}
	printWaits(&rows, key, times, [4]waitPair{}, counts[key])
	for i, suffix := range []string{"— | 10 | 1.234 |", "0 | 20 | 2.468 |", "1 | 30 | 3.702 |", "2 | 40 | 4.936 |"} {
		line := strings.Split(rows.String(), "\n")[i]
		if !strings.HasPrefix(line, fmt.Sprintf("| split | %d | %d.000 |", i+1, i+1)) || !strings.HasSuffix(line, "| "+suffix) {
			t.Errorf("misaligned counters: %s", line)
		}
	}
}

func TestClientMemory(t *testing.T) {
	key := scenario{"json", "256", "reuse"}
	data := map[scenario]series{key: {}}
	var log strings.Builder
	for r := 1; r <= 4; r++ {
		fmt.Fprintf(&log, "client-memory %d reuse json 256 512 3 0\n", r)
	}
	valid := log.String()
	got, err := readClientMemory(strings.NewReader(valid), data)
	if err != nil || got[key][3] != (clientMemory{512, 3, 0}) {
		t.Fatalf("unexpected samples %v: %v", got, err)
	}
	for _, bad := range []string{"", valid + valid, strings.Replace(valid, "256", "512", 1),
		strings.Replace(valid, "512 3", "512 -3", 1), strings.Replace(valid, " 1 ", " 0 ", 1)} {
		if _, err := readClientMemory(strings.NewReader(bad), data); err == nil {
			t.Fatal("accepted invalid client memory data")
		}
	}
}

func TestIdenticalBuilds(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for log, want := range map[string]bool{
		a + "  baseline\n" + a + "  /tmp/a b/compare\n": true,
		a + "  baseline\n" + b + "  /tmp/compare\n":     false,
		a + "  baseline\n": false,
		"":                 false,
	} {
		if got, err := identicalBuilds(strings.NewReader(log)); err != nil || got != want {
			t.Errorf("log %q: got %v, %v", log, got, err)
		}
	}
}

func TestTailPairs(t *testing.T) {
	before := series{{7: 10}, {7: 100}, {7: 200}, {7: 1000}}
	after := series{{7: 20}, {7: 90}, {7: 200}, {7: 800}}
	var out strings.Builder
	printTailPairs(&out, before, after)
	if !strings.Contains(out.String(), "median -5.00%, range -20.00% to +100.00%. Lower in 2, higher in 1, tied in 1.") {
		t.Fatal(out.String())
	}
}

func TestSplitLog(t *testing.T) {
	var b strings.Builder
	for r := 1; r <= 4; r++ {
		mask := "server=0-1 client=2-5"
		names := []string{"baseline", "compare"}
		counts := []int{256, 512}
		paths := []string{"json", "list"}
		if r%2 == 0 {
			names = []string{"compare", "baseline"}
			counts = []int{512, 256}
		}
		if r > 2 {
			mask = "server=4-5 client=0-3"
			paths = []string{"list", "json"}
		}
		for _, name := range names {
			for _, n := range counts {
				for _, path := range paths {
					fmt.Fprintf(&b, "split round=%d build=split-%s route=%s workers=%d %s\n", r, name, path, n, mask)
				}
			}
		}
	}
	log := b.String()
	jet := strings.NewReplacer("split-baseline", "readhttp", "split-compare", "jethttp").Replace(log)
	if jetPair.checkSplitLog(strings.NewReader(jet)) != nil || jetPair.checkSplitLog(strings.NewReader(log)) == nil || splitTail.checkSplitLog(strings.NewReader(jet)) == nil {
		t.Fatal("experimental and ordinary placements must be distinct")
	}
	if err := splitTail.checkSplitLog(strings.NewReader("other log\n" + log)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{log + log, log[:len(log)/2], strings.Replace(log, "client=2-5", "client=0-3", 1), strings.Replace(log, "server=4-5", "server=0-1", 1), strings.Replace(log, "baseline", "compare", 1)} {
		if splitTail.checkSplitLog(strings.NewReader(bad)) == nil {
			t.Fatal("accepted invalid placement")
		}
	}
}

func TestVariationLog(t *testing.T) {
	k := scenario{"json", "256", "jethttp"}
	data := map[scenario]series{k: {}}
	var log strings.Builder
	for r := 1; r <= 4; r++ {
		fmt.Fprintf(&log, "variation %d jethttp json 256 768000 768 2048 1024\n", r)
	}
	s := log.String()
	if v, err := readVariation(strings.NewReader(s), data, 1024); err != nil || v[k][3] != (variation{1, 2, 1}) {
		t.Fatal(v, err)
	}
	for _, bad := range []string{"", s + s, strings.Replace(s, "768 ", "769 ", 1), strings.Replace(s, "json", "list", 1), strings.Replace(s, " 1 ", " 5 ", 1)} {
		if _, err := readVariation(strings.NewReader(bad), data, 1024); err == nil {
			t.Fatal("accepted invalid latency variation")
		}
	}
}
