package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type trafficSample struct {
	Requests int64 `json:"requests"`
	Errors   int64 `json:"errors"`
	P95      int64 `json:"p95_ms"`
}

type stageReport struct {
	Percent int `json:"percent"`
	trafficSample
	Baseline      *trafficSample `json:"baseline,omitempty"`
	BaselineStage int            `json:"baseline_stage,omitempty"`
	Window        string         `json:"window,omitempty"`
	Elapsed       int64          `json:"elapsed_ms,omitempty"`
}

type canaryPlan struct {
	id           string
	progress     io.Writer
	minimum      int64
	maxErrors    float64
	maxP95       time.Duration
	adaptive     bool
	growth, rise float64
	slack        time.Duration
	call         func(context.Context, string, int) (stageReport, error)
}

// A deployment ID fences each stage, including the rollback after cancellation.
func (c *canaryPlan) configure(path, from, to string) error {
	if c.minimum < 1 || math.IsNaN(c.maxErrors) || c.maxErrors < 0 || c.maxErrors > 100 || c.maxP95 < time.Millisecond {
		return errors.New("canary requires positive -min-requests, -max-errors in [0,100] and -max-p95 of at least 1ms")
	}
	protocol := "canary-v1"
	if c.adaptive {
		if math.IsNaN(c.growth) || math.IsInf(c.growth, 0) || c.growth < 0 ||
			math.IsNaN(c.rise) || c.rise < 0 || c.rise > 100 || c.slack < 0 || c.slack%time.Millisecond != 0 {
			return errors.New("adaptive rollout requires finite nonnegative p95 growth, whole milliseconds of slack and error rise in [0,100]")
		}
		protocol = "canary-v2"
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	c.id = id
	c.call = func(ctx context.Context, action string, percent int) (stageReport, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, protocol, from, to, id, action, strconv.Itoa(percent))
		var output limitedOutput
		if action == "stats" {
			cmd.Stdout = &output
			cmd.WaitDelay = time.Second
		}
		if err := cmd.Start(); err != nil {
			return stageReport{}, fmt.Errorf("%w: adapter did not start", errUnchanged)
		}
		if err := cmd.Wait(); err != nil {
			if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 3 {
				return stageReport{}, errUnchanged
			}
			return stageReport{}, errors.New("canary adapter did not confirm " + action)
		}
		if action == "stats" {
			return readSample(output.String(), id, percent, c.adaptive)
		}
		return stageReport{}, nil
	}
	return nil
}

type limitedOutput struct{ strings.Builder }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 256 {
		return 0, errors.New("oversized adapter response")
	}
	return b.Builder.Write(p)
}

// Require every field. A missing counter must never default to zero.
func readSample(line, id string, percent int, adaptive bool) (stageReport, error) {
	fields := strings.Fields(line)
	invalid := errors.New("invalid or stale canary metrics")
	size := 5
	if adaptive {
		size = 8
	}
	if len(fields) != size || fields[0] != id || fields[1] != strconv.Itoa(percent) {
		return stageReport{}, invalid
	}
	s := stageReport{Percent: percent}
	if !s.trafficSample.parse(fields[2:5]) {
		return stageReport{}, invalid
	}
	if adaptive {
		s.Baseline = &trafficSample{}
		if !s.Baseline.parse(fields[5:]) || percent == 100 && s.Baseline.Requests != 0 {
			return stageReport{}, invalid
		}
	}
	return s, nil
}

func (s *trafficSample) parse(fields []string) bool {
	for i, field := range []*int64{&s.Requests, &s.Errors, &s.P95} {
		n, err := strconv.ParseInt(fields[i], 10, 64)
		if err != nil || n < 0 {
			return false
		}
		*field = n
	}
	return s.Errors <= s.Requests && (s.Requests == 0) == (s.P95 == 0)
}

func (p rollout) progress(ctx context.Context, r rolloutReport) rolloutReport {
	r.Deployment = p.canary.id
	for _, percent := range []int{5, 25, 50, 100} {
		if _, err := p.canary.call(ctx, "step", percent); err != nil {
			r.Failure = fmt.Sprintf("%d%%: %v", percent, err)
			if percent == 5 && errors.Is(err, errUnchanged) {
				return r
			}
			return p.recoverRoute(ctx, r)
		}
		r.Stages = append(r.Stages, stageReport{Percent: percent})
		if p.canary.progress != nil {
			fmt.Fprintf(p.canary.progress, "Canary %s: observing %d%% for %s\n", r.Deployment, percent, p.observe)
		}
		if failure := p.observeStage(ctx, &r); failure != "" {
			r.Failure = fmt.Sprintf("%d%%: %s", percent, failure)
			return p.recoverRoute(ctx, r)
		}
	}
	if _, err := p.canary.call(ctx, "commit", 100); err != nil {
		r.Failure = "commit: " + err.Error()
		return p.recoverRoute(ctx, r)
	}
	r.Outcome = "promoted"
	return r
}

func (p rollout) observeStage(ctx context.Context, r *rolloutReport) string {
	stage := &r.Stages[len(r.Stages)-1]
	start := time.Now()
	until := start.Add(p.observe)
	deadline := until
	c := p.canary
	var reference *trafficSample
	if c.adaptive {
		stage.Window = "standard"
		defer func() { stage.Elapsed = time.Since(start).Milliseconds() }()
		deadline = until.Add(p.observe)
		if stage.Percent == 100 {
			previous := r.Stages[len(r.Stages)-2]
			if previous.Percent != 50 || previous.Baseline == nil || previous.Baseline.Requests < c.minimum {
				return "missing 50% baseline"
			}
			reference = previous.Baseline
		}
	}
	checkAt := until
	nextSample := start.Add(2 * time.Second)
	if c.adaptive && stage.Percent < 100 && p.observe/2 < 2*time.Second {
		nextSample = start.Add(p.observe / 2)
	}
	for {
		r.Checks++
		if stage.Percent == 100 {
			if failure := p.check(ctx, p.via, p.to); failure != "" {
				return "route: " + failure
			}
		} else {
			// Each connection can land on either release. Probe the candidate
			// directly as well so a small share cannot hide a failed instance.
			if failure := p.check(ctx, p.candidate, p.to); failure != "" {
				return "candidate: " + failure
			}
			if failure := p.check(ctx, p.via, p.from, p.to); failure != "" {
				return "route: " + failure
			}
		}
		now := time.Now()
		if !now.Before(nextSample) || !now.Before(checkAt) {
			s, err := c.call(ctx, "stats", stage.Percent)
			if err != nil {
				return "cannot verify metrics: " + err.Error()
			}
			if s.reset(stage.trafficSample) {
				return "candidate counters reset"
			}
			if c.adaptive {
				if s.Baseline == nil {
					return "missing baseline metrics"
				}
				if reference != nil {
					s.Baseline = reference
				}
				if stage.Baseline != nil && s.Baseline.reset(*stage.Baseline) {
					return "baseline counters reset"
				}
				stage.Baseline = s.Baseline
				stage.BaselineStage = min(stage.Percent, 50)
			}
			stage.trafficSample = s.trafficSample
			decision, failure := c.evaluate(*stage)
			if failure != "" {
				return failure
			}
			if decision == advanceEarly && now.Before(until) && now.Sub(start) >= p.observe/2 {
				stage.Window = "accelerated"
				return ""
			}
			if !now.Before(until) {
				if decision != waitForData {
					return ""
				}
				if !now.Before(deadline) {
					if stage.Requests < c.minimum {
						return "insufficient candidate traffic"
					}
					return "insufficient baseline traffic"
				}
				stage.Window = "extended"
				checkAt = deadline
			}
			nextSample = time.Now().Add(2 * time.Second)
		}
		select {
		case <-ctx.Done():
			return ctx.Err().Error()
		case <-time.After(min(time.Until(checkAt), time.Until(nextSample), 500*time.Millisecond)):
		}
	}
}

func (s trafficSample) reset(old trafficSample) bool {
	return s.Errors < old.Errors || s.Requests-s.Errors < old.Requests-old.Errors
}

type stageDecision int

const (
	waitForData stageDecision = iota
	advance
	advanceEarly
)

// Hard limits apply as soon as the candidate has enough traffic, even
// when the baseline has not reached the comparison minimum yet.
func (c *canaryPlan) evaluate(s stageReport) (stageDecision, string) {
	if s.Requests < c.minimum {
		return waitForData, ""
	}
	rate := 100 * float64(s.Errors) / float64(s.Requests)
	if rate > c.maxErrors {
		return waitForData, "candidate error rate above limit"
	}
	if s.P95 > c.maxP95.Milliseconds() {
		return waitForData, "candidate p95 above limit"
	}
	if !c.adaptive {
		return advance, ""
	}
	b := s.Baseline
	if b == nil || b.Requests < c.minimum {
		return waitForData, ""
	}
	if rate > 100*float64(b.Errors)/float64(b.Requests)+c.rise {
		return waitForData, "candidate error rate above baseline allowance"
	}
	if float64(s.P95-b.P95) > max(float64(c.slack.Milliseconds()), float64(b.P95)*c.growth/100) {
		return waitForData, "candidate p95 above baseline allowance"
	}
	if s.Percent < 100 && s.Requests/2 >= c.minimum && b.Requests/2 >= c.minimum &&
		s.Errors == 0 && b.Errors == 0 && s.P95 <= b.P95 {
		return advanceEarly, ""
	}
	return advance, ""
}
