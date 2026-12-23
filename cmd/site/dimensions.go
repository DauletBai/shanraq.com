package main

import (
	"compress/gzip"
	"encoding/csv"
	"errors"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"

	"shanraq.com/jethttp/web"
)

// Optional DB-IP Country Lite CSV. Match locally and retain only country totals.
type countryRange struct {
	first, last netip.Addr
	code        string
}
type countries []countryRange

func readCountries(path string) (countries, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return parseCountries(z)
}

func parseCountries(src io.Reader) (countries, error) {
	reader := csv.NewReader(src)
	reader.FieldsPerRecord = 3
	reader.ReuseRecord = true
	var ranges countries
	for {
		row, err := reader.Read()
		if err == io.EOF && len(ranges) > 0 {
			return ranges, nil
		}
		if err != nil {
			return nil, err
		}
		start, e1 := netip.ParseAddr(row[0])
		end, e2 := netip.ParseAddr(row[1])
		code := row[2]
		if e1 != nil || e2 != nil || start.BitLen() != end.BitLen() || start.Compare(end) > 0 || len(code) != 2 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" ||
			(len(ranges) > 0 && ranges[len(ranges)-1].last.Compare(start) >= 0) {
			return nil, errors.New("invalid country range or overlapping records")
		}
		ranges = append(ranges, countryRange{start, end, strings.Clone(code)})
	}
}

func (c countries) lookup(addr string) string {
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return "Unknown"
	}
	i := sort.Search(len(c), func(i int) bool { return c[i].last.Compare(ip) >= 0 })
	if i == len(c) || ip.Compare(c[i].first) < 0 || c[i].code == "ZZ" {
		return "Unknown"
	}
	return c[i].code
}

// Keep the vocabulary bounded. The raw User-Agent and client IP never enter the snapshot.
func classify(agent string) (browser, system, device string) {
	ua := strings.ToLower(agent)
	has := func(part string) bool { return strings.Contains(ua, part) }
	switch {
	case has("edg/"), has("edgios/"), has("edga/"):
		browser = "Edge"
	case has("opr/"), has("opios/"):
		browser = "Opera"
	case has("samsungbrowser/"):
		browser = "Samsung Internet"
	case has("firefox/"), has("fxios/"):
		browser = "Firefox"
	case has("chrome/"), has("crios/"):
		browser = "Chrome"
	case has("safari/"):
		browser = "Safari"
	default:
		browser = "Other"
	}
	switch {
	case has("ipad"), has("iphone"), has("ipod"), has("macintosh") && has("mobile/"):
		system = "iOS"
	case has("android"):
		system = "Android"
	case has("windows"):
		system = "Windows"
	case has("cros"):
		system = "ChromeOS"
	case has("macintosh"):
		system = "macOS"
	case has("linux"):
		system = "Linux"
	default:
		system = "Other"
	}
	switch {
	case has("ipad"), has("tablet"), system == "Android" && !has("mobile"), system == "iOS" && has("macintosh"):
		device = "Tablet"
	case has("mobile"), system == "iOS", system == "Android":
		device = "Mobile"
	case system != "Other":
		device = "Desktop"
	default:
		device = "Other"
	}
	return
}

func (t *traffic) dimensions(r *web.Request) [4]string {
	browser, system, device := classify(r.Header.Get("User-Agent"))
	country := "Unknown"
	if len(t.countries) > 0 {
		country = t.countries.lookup(siteClient(r, t.production))
	}
	return [4]string{"browser:" + browser, "os:" + system, "device:" + device, "country:" + country}
}
