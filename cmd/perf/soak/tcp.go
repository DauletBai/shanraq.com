package main

import (
	"os"
	"strconv"
	"strings"
)

// These counters cover the entire server network namespace, including
// proxy-to-backend traffic. Missing counters stay absent in the report.
type tcpStats struct{ OutSegs, RetransSegs uint64 }

func readTCP() *tcpStats {
	b, err := os.ReadFile("/proc/net/snmp")
	if err != nil {
		return nil
	}
	return parseTCP(string(b))
}

func parseTCP(s string) *tcpStats {
	var names []string
	for line := range strings.Lines(s) {
		if !strings.HasPrefix(line, "Tcp:") {
			continue
		}
		values := strings.Fields(line)
		if names == nil {
			names = values
			continue
		}
		if len(names) != len(values) {
			return nil
		}
		var stats tcpStats
		var out, retrans bool
		for i, k := range names {
			if k != "OutSegs" && k != "RetransSegs" {
				continue
			}
			n, err := strconv.ParseUint(values[i], 10, 64)
			if err != nil {
				return nil
			}
			if k == "OutSegs" {
				stats.OutSegs = n
				out = true
			} else {
				stats.RetransSegs = n
				retrans = true
			}
		}
		if out && retrans {
			return &stats
		}
		return nil
	}
	return nil
}

func delta(a, b *tcpStats) *tcpStats {
	if a == nil || b == nil || a.OutSegs > b.OutSegs || a.RetransSegs > b.RetransSegs {
		return nil
	}
	return &tcpStats{b.OutSegs - a.OutSegs, b.RetransSegs - a.RetransSegs}
}
