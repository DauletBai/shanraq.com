package main

import (
	"bytes"
	"encoding/csv"
	"sync"
)

type settlementStep struct {
	Event, BankA, BankB, Total, Postings string
}

// The examples replay recorded output from the Rust workspace.
func recording(name string, fields, count int) [][]string {
	raw, err := publicFiles.ReadFile("static/" + name + ".csv")
	if err != nil {
		panic(err)
	}
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = fields
	rows, err := r.ReadAll()
	if err != nil || len(rows) != count+1 {
		panic("invalid recording: " + name)
	}
	return rows[1:]
}

var settlementSteps = sync.OnceValue(func() []settlementStep {
	rows := recording("settlement", 5, 4)
	steps := make([]settlementStep, 0, len(rows))
	for _, row := range rows {
		steps = append(steps, settlementStep{row[0], row[1], row[2], row[3], row[4]})
	}
	return steps
})

type paymentDecision struct {
	Status, BookedA, ReservedA, AvailableA, BookedB, Postings string
}

var paymentDecisions = sync.OnceValue(func() []paymentDecision {
	rows := recording("lifecycle", 6, 3)
	steps := make([]paymentDecision, len(rows))
	for i, status := range []string{"Reserved", "Settled", "Cancelled"} {
		row := rows[i]
		if row[0] != status {
			panic("unexpected payment decision")
		}
		steps[i] = paymentDecision{row[0], row[1], row[2], row[3], row[4], row[5]}
	}
	return steps
})

type businessDayStep struct {
	Event, BankA, BankB, BankC, Queued, Settled, Expired string
	Next, Explanation                                    string
}

var businessDaySteps = sync.OnceValue(func() []businessDayStep {
	notes := [...]struct{ event, next, explanation string }{
		{"Opening balances", "Queue payments", "Three banks start with USD 1,000.00 in total. Each transfer settles individually, with no offsetting of debts."},
		{"Two payments waiting", "Fund Bank A", "Bank A owes B USD 300.00 and C an urgent USD 150.00. Neither payment fits its USD 100.00 balance. The urgent one goes first."},
		{"Urgent payment settles", "Add USD 150", "C sends A USD 200.00. A now has enough for either payment. The urgent transfer to C settles first, leaving USD 150.00 in A."},
		{"Normal payment settles", "Queue USD 50", "B sends A USD 150.00. A immediately pays B the full USD 300.00. The journal records both transfers separately."},
		{"One unfunded payment", "Close day", "A requests another USD 50.00 transfer to C. A has no funds left, so the instruction waits without changing either balance."},
		{"Day closed and reconciled", "Start again", "The last instruction expires without a posting. All four postings match the journal and the three closing balances still total USD 1,000.00."},
	}
	rows := recording("rtgs", 7, len(notes))
	steps := make([]businessDayStep, len(notes))
	for i, n := range notes {
		row := rows[i]
		if row[0] != n.event {
			panic("unexpected RTGS recording order")
		}
		steps[i] = businessDayStep{row[0], row[1], row[2], row[3], row[4], row[5], row[6], n.next, n.explanation}
	}
	return steps
})

type recoveryStep struct {
	Event, BankA, BankB, Held, Queued, Settled, Commands string
	Next, Explanation                                    string
}

var recoverySteps = sync.OnceValue(func() []recoveryStep {
	notes := [...]struct{ event, next, explanation string }{
		{"Before interruption", "Use standby", "Bank A has USD 1,000.00. A hold locks USD 400.00, leaving only USD 600.00 available. Payment PAY-17 for USD 700.00 waits in the queue."},
		{"Standby verified", "Release hold", "The primary file is offline. The engine checks the standby against the commit log and rebuilds two local copies. The hold and the payment are still in place."},
		{"Hold released", "Retry PAY-17", "Cancelling the hold frees enough money to settle PAY-17. Bank A pays Bank B USD 700.00 in a single posting."},
		{"Retry recognized", "Close & restore", "Bank A sends PAY-17 again. The engine returns the original receipt. The balances, posting count and number of committed commands stay the same."},
		{"Closed day restored", "Start again", "Closing the day adds one command. The offline restore checks the backup against the latest checkpoint and reproduces the closing report with one posting."},
	}
	rows := recording("recovery", 7, len(notes))
	steps := make([]recoveryStep, len(notes))
	for i, n := range notes {
		r := rows[i]
		if r[0] != n.event {
			panic("unexpected recovery recording order")
		}
		steps[i] = recoveryStep{r[0], r[1], r[2], r[3], r[4], r[5], r[6], n.next, n.explanation}
	}
	return steps
})
