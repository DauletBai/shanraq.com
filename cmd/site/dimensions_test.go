package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"shanraq.com/jethttp/web"
)

func TestCountryLookup(t *testing.T) {
	db, err := parseCountries(strings.NewReader("8.8.8.0,8.8.8.255,US\n2001:db8::,2001:db8::f,KZ\n"))
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]string{"8.8.8.0": "US", "8.8.8.255": "US", "2001:db8::f": "KZ", "9.9.9.9": "Unknown", "127.0.0.1": "Unknown", "2001:db8::10": "Unknown"} {
		if got := db.lookup(ip); got != want {
			t.Errorf("%s: %s", ip, got)
		}
	}
	if _, err := parseCountries(strings.NewReader("8.8.8.0,8.8.8.255,US\n8.8.8.2,8.8.8.4,GB\n")); err == nil {
		t.Fatal("overlapping ranges")
	}
	if file := os.Getenv("TEST_COUNTRY_DB"); file != "" {
		if _, err := readCountries(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDimensionPrivacy(t *testing.T) {
	db, _ := parseCountries(strings.NewReader("8.8.8.0,8.8.8.255,US\n"))
	stats := &traffic{production: true, countries: db}
	r := browser("POST", "/_view")
	r.RemoteAddr = "127.0.0.1:8100"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 8.8.8.8")
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; secret) Chrome/123 Safari/537.36 Edg/123")
	stats.view(web.NewResponse("test"), r)
	r.Header.Set("DNT", "1")
	stats.view(web.NewResponse("test"), r)
	h := stats.current()
	if len(h.Dimensions) != 4 {
		t.Fatal(h.Dimensions)
	}
	for _, key := range []string{"country:US", "browser:Edge", "device:Desktop", "os:Windows"} {
		if h.Dimensions[key] != 1 {
			t.Fatal(key, h.Dimensions)
		}
	}
	data, _ := json.Marshal(h)
	if strings.Contains(string(data), "8.8.8.8") || strings.Contains(string(data), "secret") {
		t.Fatal("raw header saved")
	}
	r.RemoteAddr = "1.2.3.4:9090"
	if stats.dimensions(r)[3] != "country:Unknown" {
		t.Fatal("untrusted proxy header")
	}
	for agent, want := range map[string][3]string{
		"Mozilla/5.0 (iPhone) CriOS/120 Mobile Safari/600":      {"Chrome", "iOS", "Mobile"},
		"Mozilla/5.0 (Linux; Android 12) Chrome/100 Safari/537": {"Chrome", "Android", "Tablet"},
		"Mozilla/5.0 (Macintosh) Mobile/123 Safari/600":         {"Safari", "iOS", "Tablet"},
		"Mozilla/5.0 (Linux) Firefox/130":                       {"Firefox", "Linux", "Desktop"},
	} {
		b, s, d := classify(agent)
		if [3]string{b, s, d} != want {
			t.Fatal(agent, b, s, d)
		}
	}
}

func TestDailyHistory(t *testing.T) {
	start := dayStart(500000)
	if (start+5)%24 != 0 || dayStart(start-1) != start-24 {
		t.Fatal("day boundary")
	}
	samples := []hour{
		{Start: start - 1, Free: 2},
		{Start: start, Pages: map[string]int{"/": 3}, Dimensions: map[string]int{"country:KZ": 3}, Browsers: []byte{1}},
		{Start: start + 1, Pages: map[string]int{"/": 1}, Browsers: []byte{1}},
	}
	days := dailyHistory(nil, samples, start+1)
	days = dailyHistory(days, samples, start+1)
	if len(days) != 2 || days[0].Free != 2 || days[1].Visitors != 1 || days[1].Coverage != 2 || days[1].Pages["/"] != 4 || days[1].Dimensions["country:KZ"] != 3 {
		t.Fatal(days)
	}
	encoded, _ := json.Marshal(days)
	if strings.Contains(string(encoded), "Browsers") {
		t.Fatal("retained bitmap")
	}
	days = dailyHistory(days, samples[2:], start+168)
	if days[1].Pages["/"] != 4 {
		t.Fatal("partial ring overwrote history")
	}
	days = dailyHistory(days, nil, start+365*24)
	if len(days) != 1 || days[0].Start != start {
		t.Fatal(days)
	}
	if len(dailyHistory(days, nil, start+366*24)) != 0 {
		t.Fatal("expired date")
	}
}
