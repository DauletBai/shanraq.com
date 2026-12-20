package main

import (
	"encoding/json"
	"fmt"
	"sync"
)

type dockerMetrics struct {
	Server string
	RPS    int
	P50    float64 `json:"p50_us"`
	P99    float64 `json:"p99_us"`
	CPU    float64 `json:"cpu_pct"`
}

func (m dockerMetrics) Rate() string {
	if m.RPS < 1000 {
		return fmt.Sprint(m.RPS)
	}
	return fmt.Sprintf("%d,%03d", m.RPS/1000, m.RPS%1000)
}

type dockerResults struct {
	Comparison []struct {
		Route       string
		Connections int
		Rows        []dockerMetrics
	}
	Paired []struct {
		Route                 string
		Connections, Requests int
		Before, After         dockerMetrics
	}
}

var dockerSnapshot = sync.OnceValue(func() dockerResults {
	b, err := publicFiles.ReadFile("static/docker-m2-20261220.json")
	if err != nil {
		panic(err)
	}
	var report dockerResults
	if err := json.Unmarshal(b, &report); err != nil {
		panic(err)
	}
	return report
})
