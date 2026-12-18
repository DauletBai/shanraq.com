package main

import (
	"bytes"
	"encoding/csv"
	"sync"
)

type settlementStep struct {
	Event, BankA, BankB, Total, Postings string
}

// Captured from shanraq-rtgs-demo --csv. The website only replays its output.
var settlementSteps = sync.OnceValue(func() []settlementStep {
	raw, err := publicFiles.ReadFile("static/settlement.csv")
	if err != nil {
		panic(err)
	}
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = 5
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 5 {
		panic("invalid RTGS walkthrough")
	}
	steps := make([]settlementStep, 0, len(rows)-1)
	for _, row := range rows[1:] {
		steps = append(steps, settlementStep{row[0], row[1], row[2], row[3], row[4]})
	}
	return steps
})
