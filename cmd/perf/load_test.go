package main

import (
	"bufio"
	"context"
	"net/textproto"
	"strings"
	"testing"
)

func TestJetHTTPWorkloads(t *testing.T) {
	cases, stop, err := start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cfg := settings{Workers: 3, Warmup: 5, Requests: 11, Runs: 1}
	report := newReport(cfg)
	for _, c := range cases {
		result, err := c.measure(t.Context(), cfg)
		if err != nil || result.RPS <= 0 || result.P99 < result.P50 {
			t.Fatal(c.name, result, err)
		}
		report.Samples[c.name] = []sample{result}
	}
	if err := compare(report, report, 0); err != nil {
		t.Fatal(err)
	}
	prior := report
	prior.Environment = "v1/old"
	if compare(prior, report, 99) == nil {
		t.Fatal("accepted legacy report")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cases[0].measure(ctx, cfg); err == nil {
		t.Fatal("canceled run succeeded")
	}
}
func TestRejectInvalidReplies(t *testing.T) {
	c := activeCase{media: "application/json", want: "42"}
	const prefix = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\n"
	for _, tail := range []string{"\r\n4", "\r\n43", "Content-Length: 2\r\n\r\n42", "Transfer-Encoding: chunked\r\n\r\n42", "Connection: close\r\n\r\n42"} {
		if c.check(textproto.NewReader(bufio.NewReader(strings.NewReader(prefix+tail))), make([]byte, 64)) == nil {
			t.Fatal(tail)
		}
	}
}
