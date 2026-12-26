package validation

import "slices"

// Field checks part of a typed input and records public errors by JSON name.
type Field[I any] func(map[string]string, I)

// For binds a field accessor to ordered rules once, without reflection.
func For[I, V any](name string, get func(I) V, rules ...Rule[V]) Field[I] {
	rules = slices.Clone(rules)
	return func(fields map[string]string, in I) {
		Check(fields, name, get(in), rules...)
	}
}

// Optional skips absent values. A present zero value still has to pass all rules.
func Optional[V any](rules ...Rule[V]) Rule[*V] {
	rules = slices.Clone(rules)
	return func(v *V) string {
		if v != nil {
			for _, rule := range rules {
				if code := rule(*v); code != "" {
					return code
				}
			}
		}
		return ""
	}
}

// Schema builds a reusable validator. Each invocation owns its errors.
func Schema[I any](checks ...Field[I]) func(I) map[string]string {
	checks = slices.Clone(checks)
	return func(in I) map[string]string {
		if len(checks) == 0 {
			return nil
		}
		fields := make(map[string]string)
		for _, check := range checks {
			check(fields, in)
		}
		return fields
	}
}
