package main

import (
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
)

type reportData struct {
	Environment string              `json:"environment"`
	Settings    settings            `json:"settings"`
	Samples     map[string][]sample `json:"samples"`
}

func newReport(cfg settings) reportData {
	return reportData{fmt.Sprintf("jethttp-tcp-v1/%s/%s/%s/%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0)), cfg, make(map[string][]sample)}
}

// Continue in the original round order. Only the requested number of
// rounds may change between invocations.
func (r *reportData) resume(partial reportData, cases []activeCase) error {
	want := r.Settings
	want.Runs = partial.Settings.Runs
	if want.Runs < 1 || want.Runs >= r.Settings.Runs || partial.Settings != want ||
		partial.Environment != r.Environment || len(partial.Samples) != len(cases) {
		return errors.New("incompatible partial benchmark report")
	}
	for _, c := range cases {
		if len(partial.Samples[c.name]) != want.Runs {
			return fmt.Errorf("%s: missing or incomplete case", c.name)
		}
	}
	if err := validateSamples(partial); err != nil {
		return err
	}
	r.Samples = partial.Samples
	return nil
}

func median(values []sample) sample {
	field := func(get func(sample) float64) float64 {
		data := make([]float64, len(values))
		for i, v := range values {
			data[i] = get(v)
		}
		slices.Sort(data)
		return (data[(len(data)-1)/2] + data[len(data)/2]) / 2
	}
	return sample{
		field(func(s sample) float64 { return s.RPS }),
		field(func(s sample) float64 { return s.P50 }),
		field(func(s sample) float64 { return s.P95 }),
		field(func(s sample) float64 { return s.P99 }),
	}
}

func (r reportData) print() {
	fmt.Printf("%-30s %10s %10s %10s %10s\n", "Case (medians)", "RPS", "p50 µs", "p95 µs", "p99 µs")
	for _, name := range slices.Sorted(maps.Keys(r.Samples)) {
		m := median(r.Samples[name])
		fmt.Printf("%-30s %10.0f %10.1f %10.1f %10.1f\n", name, m.RPS, m.P50, m.P95, m.P99)
	}
}

func validateSamples(report reportData) error {
	for name, runs := range report.Samples {
		if len(runs) != report.Settings.Runs || len(runs) == 0 {
			return fmt.Errorf("%s: incorrect run count", name)
		}
		for _, s := range runs {
			if s.RPS <= 0 || s.P50 <= 0 || s.P95 < s.P50 || s.P99 < s.P95 {
				return fmt.Errorf("%s: invalid sample", name)
			}
		}
	}
	return nil
}

func compare(base, current reportData, tolerance float64) error {
	if base.Settings != current.Settings || base.Environment != current.Environment || len(base.Samples) == 0 || len(base.Samples) != len(current.Samples) {
		return errors.New("incompatible reports")
	}
	if err := errors.Join(validateSamples(base), validateSamples(current)); err != nil {
		return err
	}
	var failures []error
	for _, name := range slices.Sorted(maps.Keys(current.Samples)) {
		if _, ok := base.Samples[name]; !ok {
			return fmt.Errorf("%s: missing case", name)
		}
		a, b := median(base.Samples[name]), median(current.Samples[name])
		for _, metric := range []struct {
			name          string
			before, after float64
		}{{"RPS", a.RPS, b.RPS}, {"p95", a.P95, b.P95}, {"p99", a.P99, b.P99}} {
			change := 100 * (metric.after - metric.before) / metric.before
			if metric.name == "RPS" {
				change = -change
			}
			if change > tolerance {
				failures = append(failures, fmt.Errorf("%s %s regressed %.1f%% (%.2f to %.2f, limit %.1f%%)", name, metric.name, change, metric.before, metric.after, tolerance))
			}
		}
	}
	return errors.Join(failures...)
}
