package admin

import (
	"strings"
	"testing"
	"time"
)

func TestReviewRules(t *testing.T) {
	p := Panel{fields: []Field{
		{Name: "state", Kind: "enum", Options: []string{"draft", "done"}},
		{Name: "amount", Kind: "money"},
		{Name: "optional", Kind: "int64", Nullable: true},
	}}
	first := Review{Owner: "manager", Minutes: 30}
	second := Review{Owner: "director", Minutes: 60, Field: "amount", AtLeast: 10000}
	move := Transition{From: "draft", To: "done"}
	configure := func(rule Transition) error {
		return p.Workflow(Workflow{Field: "state", Initial: "draft", Rules: []Transition{rule}})
	}
	for _, rule := range []Transition{
		move.Require(second), move.Require(first, first), move.Require(Review{Owner: "name", Minutes: 0}),
		move.Require(Review{Owner: "bad owner", Minutes: 1}),
		move.Require(first, Review{Owner: "director", Minutes: 15, Field: "optional"}),
		move.Require(first, Review{Owner: "director", Minutes: 15, Field: "state"}),
		{From: "draft", To: "done", Reviews: []Review{first}},
	} {
		if configure(rule) == nil {
			t.Fatal("accepted invalid review", rule)
		}
	}
	for _, backup := range []Review{
		{Owner: "manager", Minutes: 30, BackupMinutes: 15},
		{Owner: "manager", Minutes: 30, Backup: "deputy"},
		{Owner: "manager", Minutes: 30, Backup: "deputy", BackupMinutes: 43201},
		{Owner: "manager", Minutes: 30, Backup: "manager", BackupMinutes: 1},
		{Owner: "manager", Minutes: 30, Backup: "director", BackupMinutes: 1},
		{Owner: "manager", Minutes: 30, Backup: "bad name", BackupMinutes: 1},
	} {
		if configure(move.Require(backup, second)) == nil {
			t.Fatal("accepted invalid backup", backup)
		}
	}
	if err := configure(move.Require(first, second)); err != nil || p.flow.usesBackup() {
		t.Fatal("legacy rule changed", err)
	}
	first.Backup, first.BackupMinutes = "deputy", 15
	rule := move.Require(first, second)
	if err := configure(rule); err != nil {
		t.Fatal(err)
	}
	rule.Reviews[0].Backup = ""
	if !p.flow.usesBackup() {
		t.Fatal("lost backup on copy")
	}
	rule.Reviews[1].AtLeast = 1
	saved := p.flow.Rules[0]
	for raw, want := range map[string]int{`{"amount":9999}`: 1, `{"amount":10000}`: 2, `{"amount":9223372036854775807}`: 2} {
		if steps, err := saved.plan([]byte(raw)); err != nil || len(steps) != want {
			t.Fatal(steps, err)
		}
	}
	for _, raw := range []string{`{}`, `{"amount":null}`, `{"amount":1.2}`, `{"amount":9223372036854775808}`} {
		if _, err := saved.plan([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestWebhookSignature(t *testing.T) {
	now := time.Unix(1700000000, 0)
	key := []byte(strings.Repeat("k", 32))
	stamp, sig, err := SignWebhook(key, []byte("{}"), now)
	if err != nil || stamp != "1700000000" || sig != "0b3b35525c10b3757ffa78df69037021fc3168d8390a51a4fcb4a8d56a25b557" {
		t.Fatal(stamp, sig, err)
	}
	if _, _, err = SignWebhook(key[:31], []byte("{}"), now); err == nil {
		t.Fatal("short key")
	}
	if _, _, err = SignWebhook(key, nil, now); err == nil {
		t.Fatal("empty body")
	}
}
