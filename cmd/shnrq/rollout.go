package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"shanraq.com/config"
)

type rollout struct {
	canary                  *canaryPlan
	current, candidate, via string
	from, to, host, smoke   string
	timeout, observe        time.Duration
	client                  *http.Client
	switchRoute             func(context.Context, string, string) error
}

type rolloutReport struct {
	Deployment string        `json:"deployment_id,omitempty"`
	Stages     []stageReport `json:"stages,omitempty"`
	Outcome    string        `json:"outcome"`
	From       string        `json:"from"`
	To         string        `json:"to"`
	Checks     int           `json:"checks"`
	Failure    string        `json:"failure,omitempty"`
	Recovery   string        `json:"recovery_failure,omitempty"`
}

func runRollout(ctx context.Context, args []string, out io.Writer) error {
	var plan rollout
	fs := flag.NewFlagSet("rollout", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: shnrq rollout [flags] ROUTED_ORIGIN")
		fs.PrintDefaults()
	}
	fs.StringVar(&plan.current, "current", "", "direct origin of the running release")
	fs.StringVar(&plan.candidate, "candidate", "", "direct origin of the new release")
	fs.StringVar(&plan.from, "from", "", "current release ID")
	fs.StringVar(&plan.to, "to", "", "candidate release ID")
	fs.StringVar(&plan.host, "host", "", "HTTP Host override for all probes")
	fs.StringVar(&plan.smoke, "smoke", "", "also require a 2xx response on a read-only GET path")
	fs.DurationVar(&plan.timeout, "timeout", 30*time.Second, "candidate startup budget")
	fs.DurationVar(&plan.observe, "observe", 30*time.Second, "observation window per stage")
	progressive := fs.Bool("canary", false, "shift 5%, 25%, 50% and 100% through a canary-v1 adapter")
	var policy canaryPlan
	fs.BoolVar(&policy.adaptive, "adaptive", false, "adjust canary observation windows using canary-v2 baseline metrics")
	fs.Float64Var(&policy.growth, "max-p95-growth", 25, "maximum p95 increase over the baseline in percent")
	fs.DurationVar(&policy.slack, "p95-slack", 2*time.Millisecond, "minimum allowed p95 increase for timing noise")
	fs.Float64Var(&policy.rise, "max-error-rise", 0.5, "maximum error rate increase in percentage points")
	fs.Int64Var(&policy.minimum, "min-requests", 20, "minimum completed candidate requests per canary stage")
	fs.Float64Var(&policy.maxErrors, "max-errors", 1, "maximum candidate error percentage per canary stage")
	fs.DurationVar(&policy.maxP95, "max-p95", 500*time.Millisecond, "maximum candidate p95 per canary stage")
	adapter := fs.String("switch", "", "absolute path to a trusted route switch executable")
	asJSON := fs.Bool("json", false, "print one JSON report")
	if err := fs.Parse(args); err != nil {
		return err
	}
	plan.current = probeOrigin(plan.current)
	plan.candidate = probeOrigin(plan.candidate)
	plan.via = probeOrigin(fs.Arg(0))
	if fs.NArg() != 1 || plan.current == "" || plan.candidate == "" || plan.via == "" ||
		strings.EqualFold(plan.current, plan.candidate) || strings.EqualFold(plan.current, plan.via) || strings.EqualFold(plan.candidate, plan.via) {
		return errors.New("rollout requires three distinct HTTP or HTTPS origins (-current, -candidate and the routed URL)")
	}
	if !validRelease(plan.from) || !validRelease(plan.to) || plan.from == plan.to || strings.HasPrefix(plan.from, "-") || strings.HasPrefix(plan.to, "-") {
		return errors.New("provide distinct release IDs in -from and -to without leading hyphens")
	}
	if plan.host != "" && !config.ValidAuthority(plan.host) {
		return errors.New("invalid -host")
	}
	if plan.smoke != "" {
		u, err := url.ParseRequestURI(plan.smoke)
		if err != nil || u.Path != plan.smoke || !strings.HasPrefix(u.Path, "/") ||
			strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\?#") {
			return errors.New("-smoke requires a local path without query or fragment")
		}
	}
	if plan.timeout <= 0 || plan.observe <= 0 {
		return errors.New("-timeout and -observe must be positive")
	}
	if !filepath.IsAbs(*adapter) {
		return errors.New("-switch requires an absolute executable path")
	}
	if _, err := exec.LookPath(*adapter); err != nil {
		return errors.New("cannot execute -switch adapter")
	}
	plan.switchRoute = routeAdapter(*adapter)
	var policyError error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "max-p95-growth", "p95-slack", "max-error-rise":
			if !policy.adaptive {
				policyError = errors.New("relative thresholds require -adaptive")
			}
		case "min-requests", "max-errors", "max-p95":
			if !*progressive && !policy.adaptive {
				policyError = errors.New("traffic thresholds require -canary or -adaptive")
			}
		}
	})
	if policyError != nil {
		return policyError
	}
	if *progressive || policy.adaptive {
		if err := policy.configure(*adapter, plan.from, plan.to); err != nil {
			return err
		}
		plan.canary = &policy
		if !*asJSON {
			policy.progress = out
		}
	}
	plan.client = probeClient()
	// Reach the specified origins directly and sample fresh connections.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	plan.client.Transport = transport
	result := plan.execute(ctx)
	var err error
	if *asJSON {
		err = json.NewEncoder(out).Encode(result)
	} else {
		for _, stage := range result.Stages {
			if _, err := fmt.Fprintf(out, "%d%%: %d requests, %d errors, p95 %d ms\n", stage.Percent, stage.Requests, stage.Errors, stage.P95); err != nil {
				return err
			}
			if b := stage.Baseline; b != nil {
				if _, err := fmt.Fprintf(out, "  Baseline at %d%%: %d requests, %d errors, p95 %d ms. Window: %s (%d ms)\n", stage.BaselineStage, b.Requests, b.Errors, b.P95, stage.Window, stage.Elapsed); err != nil {
					return err
				}
			}
		}
		_, err = fmt.Fprintf(out, "%s -> %s: %s (%d routed checks)\n", plan.from, plan.to, result.Outcome, result.Checks)
	}
	if err != nil {
		return err
	}
	if result.Recovery != "" {
		return fmt.Errorf("rollout %s: %s / %s", result.Outcome, result.Failure, result.Recovery)
	}
	if result.Failure != "" {
		return fmt.Errorf("rollout %s: %s", result.Outcome, result.Failure)
	}
	return nil
}

var errUnchanged = errors.New("route change rejected without mutation")

// The adapter must compare the active release with the first argument and
// switch atomically. Only exit 3 guarantees that the route was untouched.
func routeAdapter(path string) func(context.Context, string, string) error {
	return func(ctx context.Context, from, to string) error {
		cmd := exec.CommandContext(ctx, path, from, to)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("%w: adapter did not start", errUnchanged)
		}
		if err := cmd.Wait(); err != nil {
			if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 3 {
				return errUnchanged
			}
			return errors.New("adapter did not confirm the switch")
		}
		return nil
	}
}

func (p rollout) check(ctx context.Context, origin, release string, alternate ...string) string {
	_, _, failure := probePair(ctx, p.client, origin, p.host, release, alternate...)
	if failure == "" {
		failure = p.checkPage(ctx, origin)
	}
	if ctx.Err() != nil {
		return ctx.Err().Error()
	}
	return failure
}

func (p rollout) checkPage(ctx context.Context, origin string) string {
	if p.smoke == "" {
		return ""
	}
	resp, err := probeRequest(ctx, p.client, origin, p.smoke, p.host)
	if err != nil {
		return "smoke request failed"
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("smoke HTTP %d", resp.StatusCode)
	}
	return ""
}

func (p rollout) change(ctx context.Context, from, to string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.switchRoute(ctx, from, to)
}

func (p rollout) execute(ctx context.Context) rolloutReport {
	r := rolloutReport{Outcome: "rejected", From: p.from, To: p.to}
	startup, cancel := context.WithTimeout(ctx, p.timeout)
	ready := waitReady(startup, p.client, p.candidate, p.host, p.to, 2)
	cancel()
	if !ready.Ready {
		r.Failure = "candidate: " + ready.Failure
		return r
	}
	if failure := p.checkPage(ctx, p.candidate); failure != "" {
		r.Failure = "candidate: " + failure
		return r
	}
	if failure := p.check(ctx, p.current, p.from); failure != "" {
		r.Failure = "current: " + failure
		return r
	}
	if failure := p.check(ctx, p.via, p.from); failure != "" {
		r.Failure = "route before switch: " + failure
		return r
	}

	if p.canary != nil {
		return p.progress(ctx, r)
	}
	if err := p.change(ctx, p.from, p.to); err != nil {
		r.Failure = err.Error()
		if errors.Is(err, errUnchanged) {
			return r
		}
	} else {
		until := time.Now().Add(p.observe)
		for {
			r.Checks++
			if failure := p.check(ctx, p.via, p.to); failure != "" {
				r.Failure = "route after switch: " + failure
				break
			}
			left := time.Until(until)
			if left <= 0 && r.Checks >= 2 {
				r.Outcome = "promoted"
				return r
			}
			select {
			case <-ctx.Done():
			case <-time.After(min(left, 500*time.Millisecond)):
			}
		}
	}

	return p.recoverRoute(ctx, r)
}

func (p rollout) recoverRoute(ctx context.Context, r rolloutReport) rolloutReport {
	// An interrupted or timed-out switch may already have changed the route.
	// Recovery has its own bounded budget even after SIGINT or SIGTERM.
	recovery, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer stop()
	r.Outcome = "manual_intervention"
	if failure := p.check(recovery, p.current, p.from); failure != "" {
		r.Recovery = "previous release unavailable: " + failure
		return r
	}
	var err error
	if p.canary != nil {
		_, err = p.canary.call(recovery, "abort", 0)
	} else {
		err = p.change(recovery, p.to, p.from)
	}
	if failure := p.check(recovery, p.via, p.from); failure != "" {
		r.Recovery = "previous route unverified: " + failure
		if err != nil {
			r.Recovery += " (" + err.Error() + ")"
		}
		return r
	}
	if err != nil && (p.canary != nil || !errors.Is(err, errUnchanged)) {
		r.Recovery = "previous route observed but rollback not confirmed"
		return r
	}
	r.Outcome = "rolled_back"
	return r
}
