package main

import "slices"

// Keep daily totals in Kazakhstan time. Only the seven-day hourly ring
// contains browser bitmaps. Daily visitor estimates are not additive.
type dailyTotal struct {
	Start                    int64
	Coverage, Visitors       int
	Pages, Demos, Dimensions map[string]int
	Latency                  [9]int
	Free, Paid               int
}

func dayStart(hour int64) int64 { return (hour+5)/24*24 - 5 }

func addCounts(dst, src map[string]int) {
	for k, n := range src {
		dst[k] += n
	}
}

// The single exporter owns the archive. Rebuild recent dates instead of
// incrementing them on every flush or replaying already persisted counts.
func dailyHistory(previous []dailyTotal, hours []hour, last int64) []dailyTotal {
	today := dayStart(last)
	days := make(map[int64]dailyTotal, len(previous))
	for _, d := range previous {
		if d.Start <= today && d.Start > today-366*24 && d.Start == dayStart(d.Start) {
			days[d.Start] = d
		}
	}
	groups := make(map[int64][]hour)
	for _, h := range hours {
		if h.Start <= last && h.Start > last-168 {
			k := dayStart(h.Start)
			groups[k] = append(groups[k], h)
		}
	}
	for k, list := range groups {
		if old, ok := days[k]; ok && k < last-167 && old.Coverage >= len(list) {
			continue
		}
		d := dailyTotal{Start: k, Coverage: len(list), Pages: map[string]int{}, Demos: map[string]int{}, Dimensions: map[string]int{}}
		d.Visitors = audience(list, k+23, 24)
		for _, h := range list {
			addCounts(d.Pages, h.Pages)
			addCounts(d.Demos, h.Demos)
			addCounts(d.Dimensions, h.Dimensions)
			d.Free += h.Free
			d.Paid += h.Paid
			if len(h.Pages) > 0 && len(h.Browsers) == 0 {
				d.Visitors = -1
			}
			for i, n := range h.Latency {
				d.Latency[i] += n
			}
		}
		days[k] = d
	}
	out := make([]dailyTotal, 0, len(days))
	for _, d := range days {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b dailyTotal) int { return int(a.Start - b.Start) })
	return out
}
