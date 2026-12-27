package types

import (
	"database/sql"
	"database/sql/driver"
	json "encoding/json/v2"
	"testing"
	"time"
)

func TestDatabaseBoundaries(t *testing.T) {
	type column interface {
		sql.Scanner
		driver.Valuer
	}
	const decimal = "-12345678901234567890.123456789012345678"
	const uuid = "abcdef00-0000-4000-8000-abcdef123456"
	local := time.Date(2024, 3, 1, 0, 1, 0, 123456000, time.FixedZone("east", 5*3600))
	for _, tc := range []struct {
		name  string
		dst   column
		input any
		want  driver.Value
		bad   string
	}{
		{"day", new(Date), local, time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC), "2023-02-29"},
		{"instant", new(DateTime), local, local.UTC(), "2024-03-01T00:01:00.1234567Z"},
		{"amount", new(Decimal), []byte(decimal), decimal, decimal + "1"},
		{"uuid", new(UUID), "ABCDEF00-0000-4000-8000-ABCDEF123456", uuid, uuid + " "},
		{"document", new(JSONB), []byte("null"), "null", `{"x":1,"x":2}`},
		{"strings", new(Array[string]), []byte(`["NULL","a,b","a\"b","c\\d",""]`), `{"NULL","a,b","a\"b","c\\d",""}`, `["lost",null]`},
		{"numbers", new(Array[int64]), "[-1,0,2]", "{-1,0,2}", "[1.5]"},
		{"flags", new(Array[bool]), "[true,false]", "{true,false}", "null"},
		{"empty", new(Array[string]), "[]", "{}", "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.dst.Scan(tc.input); err != nil {
				t.Fatal(err)
			}
			if b, ok := tc.input.([]byte); ok {
				clear(b)
			}
			for _, bad := range []any{nil, int64(1), tc.bad} {
				if tc.dst.Scan(bad) == nil {
					t.Fatalf("accepted %v", bad)
				}
				if got, err := tc.dst.Value(); err != nil || got != tc.want {
					t.Fatalf("after %v: got %v, %v; want %v", bad, got, err, tc.want)
				}
			}
		})
	}
	for _, v := range []driver.Valuer{Date(""), DateTime(""), UUID(""), Decimal("1e2"), JSONB{}} {
		if _, err := v.Value(); err == nil {
			t.Errorf("accepted invalid %T", v)
		}
	}
}

func TestArrayJSONOwnership(t *testing.T) {
	src := []int64{1, 2}
	a := NewArray(src...)
	src[0] = 9
	a.Values()[1] = 8
	if b, err := json.Marshal(a); err != nil || string(b) != "[1,2]" {
		t.Fatalf("%s %v", b, err)
	}
}
