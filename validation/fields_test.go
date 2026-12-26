package validation

import "testing"

func TestSchemaOptional(t *testing.T) {
	type data struct{ Age *int }
	rules := []Rule[int]{Min(18), Max(100)}
	get := func(v data) *int { return v.Age }
	check := Schema(For("age", get, Optional(rules...)), For("age", get, Optional(Min(21))))
	rules[0] = Min(0)
	if len(check(data{})) != 0 {
		t.Fatal("missing field")
	}
	for age, want := range map[int]string{0: "too_small", 20: "too_small", 21: "", 101: "too_large"} {
		if err := check(data{&age})["age"]; err != want {
			t.Fatal(age, err)
		}
	}
	if Schema[data]()(data{}) != nil {
		t.Fatal("empty schema")
	}
}
