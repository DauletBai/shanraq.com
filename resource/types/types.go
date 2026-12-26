// Package types provides wire and PostgreSQL values for generated resources.
package types

import (
	"database/sql/driver"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Money counts minor units of a currency fixed by the application.
type Money int64

// UUID uses the canonical hyphenated representation.
type UUID string

// Date is a calendar day in YYYY-MM-DD form.
type Date string

// DateTime is an RFC3339 instant with microsecond precision.
type DateTime string

// Decimal is an exact decimal with up to 20 integral and 18 fractional digits.
type Decimal string

var uuidPattern = regexp.MustCompile("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
var decimalPattern = regexp.MustCompile("^-?(0|[1-9][0-9]{0,19})([.][0-9]{1,18})?$")
var instantPattern = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,6})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$")

func (v *UUID) UnmarshalText(b []byte) error {
	if !uuidPattern.Match(b) {
		return errors.New("invalid UUID")
	}
	*v = UUID(strings.ToLower(string(b)))
	return nil
}
func (v *Decimal) UnmarshalText(b []byte) error {
	if !decimalPattern.Match(b) {
		return errors.New("invalid decimal")
	}
	*v = Decimal(b)
	return nil
}
func (v *Date) UnmarshalText(b []byte) error {
	t, err := time.Parse(time.DateOnly, string(b))
	if err != nil || t.Year() < 1 {
		return errors.New("invalid date")
	}
	*v = Date(b)
	return nil
}
func (v *DateTime) UnmarshalText(b []byte) error {
	t, err := time.Parse(time.RFC3339Nano, string(b))
	if err != nil || !instantPattern.Match(b) || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return errors.New("invalid datetime")
	}
	*v = DateTime(t.UTC().Format(time.RFC3339Nano))
	return nil
}
func (v Date) Value() (driver.Value, error) {
	if err := v.UnmarshalText([]byte(v)); err != nil {
		return nil, err
	}
	return time.Parse(time.DateOnly, string(v))
}
func (v DateTime) Value() (driver.Value, error) {
	if err := v.UnmarshalText([]byte(v)); err != nil {
		return nil, err
	}
	return time.Parse(time.RFC3339Nano, string(v))
}
func (v Decimal) Value() (driver.Value, error) { return string(v), v.UnmarshalText([]byte(v)) }
func (v UUID) Value() (driver.Value, error)    { return string(v), v.UnmarshalText([]byte(v)) }

func text(src any) ([]byte, error) {
	switch s := src.(type) {
	case string:
		return []byte(s), nil
	case []byte:
		return s, nil
	}
	return nil, fmt.Errorf("unsupported database value %T", src)
}
func (v *Date) Scan(src any) error {
	if t, ok := src.(time.Time); ok {
		src = t.Format(time.DateOnly)
	}
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalText(b)
}
func (v *DateTime) Scan(src any) error {
	if t, ok := src.(time.Time); ok {
		src = t.UTC().Format(time.RFC3339Nano)
	}
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalText(b)
}
func (v *Decimal) Scan(src any) error {
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalText(b)
}
func (v *UUID) Scan(src any) error {
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalText(b)
}

// JSONB holds an immutable JSON document. SQL NULL uses a nil *JSONB.
type JSONB struct{ raw string }

func (v *JSONB) UnmarshalJSON(b []byte) error {
	if !jsontext.Value(b).IsValid() {
		return errors.New("invalid JSON document")
	}
	v.raw = string(b)
	return nil
}
func (v JSONB) MarshalJSON() ([]byte, error) {
	if v.raw == "" {
		return nil, errors.New("unset JSON document")
	}
	return []byte(v.raw), nil
}
func (v JSONB) Value() (driver.Value, error) { b, err := v.MarshalJSON(); return string(b), err }
func (v *JSONB) Scan(src any) error {
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalJSON(b)
}

// Array stores a one-dimensional PostgreSQL array. Read it with to_json(column)::text.
type Array[T string | int64 | bool] struct{ values []T }

// Values returns a private copy, including for an empty array.
func (v Array[T]) Values() []T                              { return append([]T{}, v.values...) }
func NewArray[T string | int64 | bool](items ...T) Array[T] { return Array[T]{append([]T{}, items...)} }
func (v Array[T]) MarshalJSON() ([]byte, error)             { return json.Marshal(v.values) }
func (v *Array[T]) UnmarshalJSON(b []byte) error {
	var items []*T
	if err := json.Unmarshal(b, &items); err != nil || items == nil {
		return errors.New("expected an array")
	}
	values := make([]T, len(items))
	for i, p := range items {
		if p == nil {
			return errors.New("null array element")
		}
		values[i] = *p
	}
	v.values = values
	return nil
}
func (v *Array[T]) Scan(src any) error {
	b, err := text(src)
	if err != nil {
		return err
	}
	return v.UnmarshalJSON(b)
}
func (v Array[T]) Value() (driver.Value, error) {
	var out strings.Builder
	out.WriteByte('{')
	for i, x := range v.values {
		if i > 0 {
			out.WriteByte(',')
		}
		if s, ok := any(x).(string); ok {
			out.WriteByte('"')
			for _, c := range s {
				if c == '"' || c == '\\' {
					out.WriteByte('\\')
				}
				out.WriteRune(c)
			}
			out.WriteByte('"')
		} else {
			fmt.Fprint(&out, x)
		}
	}
	out.WriteByte('}')
	return out.String(), nil
}
