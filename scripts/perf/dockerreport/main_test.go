package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompleteMatrix(t *testing.T) {
	for name, s := range map[string]suite{"standard": standard, "latency": latency} {
		t.Run(name, func(t *testing.T) { checkMatrix(t, s) })
	}
}

func checkMatrix(t *testing.T, s suite) {
	var b strings.Builder
	fmt.Fprintln(&b, header)
	for _, name := range servers {
		for _, route := range routes {
			for _, n := range s.connections {
				for i, rate := range []int{400, 100, 250, 150} {
					fmt.Fprintf(&b, "%d,%s,%s,%s,%s,%d,1,2,3,%.2f,45,350,4,8.5,0\n", i+1, name, route, n, s.requests, rate, float64(rate)*8.5/10000)
				}
			}
		}
	}
	csv := b.String()
	other := latency
	if s.requests == latency.requests {
		other = standard
	}
	if _, err := other.read(strings.NewReader(csv)); err == nil {
		t.Fatal("accepted the other suite")
	}

	data, err := s.read(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != len(servers)*len(routes)*len(s.connections) {
		t.Fatalf("unexpected scenario count, got %d", len(data))
	}
	row := summarize(servers[0], data[scenario{"json", "8", servers[0]}])
	if row.min != 100 || row.max != 400 || row.median[0] != 200 || row.median[7] != 4 || row.median[8] != 8.5 {
		t.Fatal(row)
	}
	_, body, _ := strings.Cut(csv, "\n")
	first, rest, _ := strings.Cut(body, "\n")
	for label, txt := range map[string]string{
		"partial":        header + "\n" + rest,
		"duplicate":      csv + first + "\n",
		"missing server": strings.Replace(csv, servers[0], "unknown", 1),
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
