package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"shanraq.com/config"
)

type readyReport struct {
	Ready       bool   `json:"ready"`
	Attempts    int    `json:"attempts"`
	Consecutive int    `json:"consecutive"`
	Health      int    `json:"health_status"`
	Readiness   int    `json:"readiness_status"`
	Failure     string `json:"last_failure,omitempty"`
}

func runReady(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ready", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: shnrq ready [flags] http[s]://host[:port]")
		fs.PrintDefaults()
	}
	host := fs.String("host", "", "HTTP Host override for a virtual host")
	release := fs.String("release", "", "require this X-Shanraq-Release on both probes")
	timeout := fs.Duration("timeout", 30*time.Second, "total time to wait")
	count := fs.Int("successes", 2, "consecutive successful probe pairs required")
	asJSON := fs.Bool("json", false, "print one JSON report")
	if err := fs.Parse(args); err != nil {
		return err
	}
	origin := probeOrigin(fs.Arg(0))
	if fs.NArg() != 1 || origin == "" {
		return errors.New("ready requires an HTTP or HTTPS origin without credentials, path, query or fragment")
	}
	if *host != "" && !config.ValidAuthority(*host) {
		return errors.New("invalid -host")
	}
	if *timeout <= 0 || *count <= 0 {
		return errors.New("-timeout and -successes must be positive")
	}
	if *release != "" && !validRelease(*release) {
		return errors.New("invalid -release")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	result := waitReady(ctx, probeClient(), origin, *host, *release, *count)
	if *asJSON {
		if err := json.NewEncoder(out).Encode(result); err != nil {
			return err
		}
	}
	if !result.Ready {
		return fmt.Errorf("readiness check failed after %d attempts (%d/%d consecutive, %s): %w", result.Attempts, result.Consecutive, *count, result.Failure, ctx.Err())
	}
	if *asJSON {
		return nil
	}
	_, err := fmt.Fprintf(out, "Ready after %d attempts (%d consecutive successful checks)\n", result.Attempts, result.Consecutive)
	return err
}

func probeOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") ||
		!config.ValidAuthority(u.Host) || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawPath != "" || strings.ContainsAny(raw, "?#") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func validRelease(id string) bool {
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r)) {
			return false
		}
	}
	return id != ""
}

func probeClient() *http.Client {
	return &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func waitReady(ctx context.Context, client *http.Client, origin, host, release string, count int) readyReport {
	var report readyReport
	for ctx.Err() == nil {
		report.Attempts++
		report.Health, report.Readiness, report.Failure = probePair(ctx, client, origin, host, release)
		if report.Failure != "" {
			report.Consecutive = 0
		} else if ctx.Err() == nil {
			report.Consecutive++
			if report.Consecutive == count {
				report.Ready = true
				return report
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	if report.Failure == "" {
		report.Failure = "insufficient successful checks"
	}
	return report
}

func probePair(ctx context.Context, client *http.Client, origin, host, release string, alternate ...string) (int, int, string) {
	health, failure := checkProbe(ctx, client, origin, "/healthz", host, release, alternate...)
	if failure != "" {
		return health, 0, failure
	}
	ready, failure := checkProbe(ctx, client, origin, "/readyz", host, release, alternate...)
	return health, ready, failure
}

func probeRequest(ctx context.Context, client *http.Client, origin, path, host string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil)
	if err != nil {
		return nil, err
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "shnrq-probe/1")
	return client.Do(req)
}

// Keep error reports independent of response bodies, headers and redirect URLs.
func checkProbe(ctx context.Context, client *http.Client, origin, path, host, release string, alternate ...string) (int, string) {
	resp, err := probeRequest(ctx, client, origin, path, host)
	if err != nil {
		return 0, path + " request failed"
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status != http.StatusOK {
		return status, fmt.Sprintf("%s HTTP %d", path, status)
	}
	if release != "" {
		values := resp.Header.Values("X-Shanraq-Release")
		if len(values) != 1 || values[0] != release && !slices.Contains(alternate, values[0]) {
			return status, path + " release mismatch"
		}
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return status, path + " expected JSON"
	}
	// Match Shanraq's complete probe response. An HTML fallback or ambiguous
	// JSON with duplicate keys must never signal readiness.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	var compact bytes.Buffer
	if err != nil || len(body) > 1024 || json.Compact(&compact, body) != nil || compact.String() != `{"status":"ok"}` {
		return status, path + " invalid probe response"
	}
	return status, ""
}
