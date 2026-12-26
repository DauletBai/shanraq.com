package types

import (
	"database/sql/driver"
	json "encoding/json/v2"
	"testing"
)

func TestBoundaries(t *testing.T) {
	for _, v := range []driver.Valuer{Date("2023-02-29"), Date("0000-01-01"), DateTime("2026-02-03T00:00:00.1234567Z"), DateTime("2026-02-03T00:00:00+24:00"), UUID("bad"), Decimal("1e5"), Decimal("0.1234567890123456789"), Decimal("100000000000000000000"), JSONB{}} {
		if _, err := v.Value(); err == nil {
			t.Errorf("accepted %v", v)
		}
	}
	var amount Decimal
	const raw = `"-99999999999999999999.123456789012345678"`
	if err := json.Unmarshal([]byte(raw), &amount); err != nil {
		t.Fatal(err)
	}
	if data, err := json.Marshal(amount); err != nil || string(data) != raw {
		t.Fatal(string(data), err)
	}
	if err := json.Unmarshal([]byte("1.5"), &amount); err == nil {
		t.Fatal("accepted floating point")
	}
	var doc JSONB
	if doc.UnmarshalJSON([]byte(`{"a":1,"a":2}`)) == nil {
		t.Fatal("duplicate key")
	}
}

func TestArrayOwnership(t *testing.T) {
	items := []string{"value"}
	a := NewArray(items...)
	items[0] = "edit"
	a.Values()[0] = "edit"
	if a.Values()[0] != "value" {
		t.Fatal("shared slice")
	}
	for _, b := range []string{`null`, `["a",null]`, `[["a"]]`} {
		if a.UnmarshalJSON([]byte(b)) == nil {
			t.Fatal(b)
		}
	}
}
