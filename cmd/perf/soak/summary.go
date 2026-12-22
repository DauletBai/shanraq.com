package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

// Replay only the measured windows. Never mix in preflight or warmup.
func replay(path string, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	var r report
	if len(raw) > limit || json.Unmarshal(raw, &r) != nil || r.Config.validate() != nil || len(r.Windows) != r.Config.Windows {
		return errors.New("expected a complete soak report up to 4 MiB")
	}
	if r.Config.Protocol != "" && (r.Edge == nil || r.Handshakes == nil) {
		return errors.New("missing TLS connection metadata")
	}
	if r.Edge != nil {
		if err := r.Edge.checkTyped(r.Config); err != nil {
			return err
		}
	}
	direct := r.Edge != nil && r.Edge.Backend == "direct"
	if e := r.Edge; e != nil && (e.MaxStreams < 0 || e.MaxStreams > 256 || (e.StreamStats && e.MaxStreams == 0)) {
		return errors.New("invalid HTTP/2 stream limit")
	}
	if direct && (r.Edge.Pooled || r.Edge.Upstream != "" || r.Warmup.UpstreamDials != 0) {
		return errors.New("direct TLS report contains proxy metadata")
	}
	if h := r.Handshakes; h != nil {
		if r.Edge == nil || h.Full < 0 || h.Full >= r.Config.sockets() || h.Resumed != r.Config.sockets()-1-h.Full || (!h.Cache && h.Resumed != 0) {
			return errors.New("TLS preflight count mismatch")
		}
	}
	for _, w := range r.Windows {
		if (r.Config.HandlerStats || r.Edge != nil && r.Edge.StreamStats) != (w.Handlers != nil) || w.ServerCPUUS < 0 {
			return errors.New("invalid handler statistics")
		}
		if direct && w.UpstreamDials != 0 {
			return errors.New("direct TLS report contains upstream connections")
		}
		if w.Missed < 0 || w.Verified < 0 || w.Verified != r.Config.Rate*int(interval/time.Second)-w.Missed {
			return errors.New("scheduled request count mismatch")
		}
		if t := w.Tail; t != nil {
			if min(t.Busy, t.Dispatch, t.RTT, t.MissedBusy) < 0 || t.MissedBusy > w.Missed ||
				t.Busy > w.Verified || t.Dispatch > w.Verified-t.Busy || t.RTT > w.Verified-t.Busy-t.Dispatch {
				return errors.New("invalid tail counts")
			}
		} else if r.Config.Lead != 0 || r.Config.Nanosleep {
			return errors.New("missing tail counts")
		}
	}
	r.summary(out)
	return nil
}

func median(v []float64) float64 {
	slices.Sort(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

func (r report) summary(out io.Writer) {
	var verified, missed, slow, hits int64
	var worst, peak int
	var maxRTT, pause float64
	var p99, p999, rtt []float64
	var lag999, rtt999, total9999, rtt9999 []float64
	var tail tailStats
	var cpu float64
	var tails, cpuSamples int
	var truncated bool
	var tcp tcpStats
	var dials, allocated, objects uint64
	var cycles int64
	var maxLive uint64
	var peakConn int64
	samples := 0
	for i, w := range r.Windows {
		if w.Verified >= 10000 && w.Total.P9999 > 0 && w.RTT.P9999 > 0 {
			total9999 = append(total9999, w.Total.P9999)
			rtt9999 = append(rtt9999, w.RTT.P9999)
		}
		if w.Tail != nil {
			tail.add(*w.Tail)
			tails++
		}
		if w.ClientCPUUS > 0 {
			cpu += w.ClientCPUUS
			cpuSamples++
		}
		peakConn = max(peakConn, w.PeakPerConn)
		dials += w.UpstreamDials
		allocated += w.AllocatedBytes
		objects += w.AllocatedObjects
		if w.TCP != nil {
			samples++
			tcp.OutSegs += w.TCP.OutSegs
			tcp.RetransSegs += w.TCP.RetransSegs
		}
		verified += int64(w.Verified)
		missed += int64(w.Missed)
		slow += int64(w.Slow)
		hits += int64(w.SlowWithGCEnd)
		pause += w.PauseUS
		cycles += w.GC
		maxLive = max(maxLive, w.LiveBytes)
		truncated = truncated || w.HistoryTruncated
		if w.Verified > 0 {
			p99 = append(p99, w.Total.P99)
			p999 = append(p999, w.Total.P999)
			rtt = append(rtt, w.RTT.P99)
			lag999 = append(lag999, w.Lag.P999)
			rtt999 = append(rtt999, w.RTT.P999)
			if peak == 0 || w.Total.P99 > r.Windows[peak-1].Total.P99 {
				peak = i + 1
			}
			if worst == 0 || w.RTT.Max > maxRTT {
				maxRTT, worst = w.RTT.Max, i+1
			}
		}
	}
	if r.Edge != nil {
		protocol := "HTTP/1.1"
		if r.Config.Protocol == "h2" {
			protocol = "HTTP/2"
		}
		fmt.Fprintf(out, "%s via TLS 1.3", protocol)
		if r.Edge.Backend != "direct" {
			fmt.Fprintf(out, " proxy (pooled=%t),", r.Edge.Pooled)
		}
		fmt.Fprintf(out, " %s backend on %s %s, %s %s\n", r.Edge.Backend, r.Edge.Platform, r.Edge.Kernel, r.Edge.Go, r.Edge.Revision)
		if peakConn > 0 {
			fmt.Fprintf(out, "Peak concurrent handlers on one connection: %d\n", peakConn)
		}
		r.streamSummary(out)
		if r.Edge.Upstream != "" {
			fmt.Fprintf(out, "Upstream %s, %d new connections during measured windows\n", r.Edge.Upstream, dials)
		}
		if samples == len(r.Windows) {
			fmt.Fprintf(out, "Server namespace TCP OutSegs %d, RetransSegs %d\n", tcp.OutSegs, tcp.RetransSegs)
		}
	}
	if h := r.Handshakes; h != nil {
		fmt.Fprintf(out, "After first connection, %d full, %d resumed\n", h.Full, h.Resumed)
		if h.Full > 0 {
			fmt.Fprintf(out, "Full TLS median %.1f µs\n", h.FullUS.P50)
		}
		if h.Resumed > 0 {
			fmt.Fprintf(out, "Resumed TLS median %.1f µs\n", h.ResumedUS.P50)
		}
	}
	if r.ConnectUS > 0 {
		fmt.Fprintf(out, "First connection %.1f µs, first response after connect %.1f µs\n", r.ConnectUS, r.FirstUS)
		if r.TLSUS > 0 {
			fmt.Fprintf(out, "TCP dial %.1f µs, TLS handshake %.1f µs\n", r.TCPUS, r.TLSUS)
		}
	}
	if r.Config.HandlerStats {
		r.handlerSummary(out)
	}
	if r.Config.BufferedJSON {
		fmt.Fprintln(out, "Monitored 64 KiB JSON response over HTTP/1.1")
	}
	fmt.Fprintf(out, "%s at %d scheduled req/s, connections=%d, workers=%d, mixed=%t, text=%t, json=%t\n", time.Duration(len(r.Windows))*interval, r.Config.Rate, r.Config.sockets(), r.Config.Workers, r.Config.Mixed, r.Config.Text, r.Config.JSON || r.Config.BufferedJSON)
	if r.Config.Burst {
		fmt.Fprintf(out, "Warmup 32 KiB → measured 128 B on the same connections, warmup live heap %.2f MiB\n", float64(r.Warmup.LiveBytes)/(1<<20))
	}
	if r.Config.ServerMemoryMiB != 0 {
		fmt.Fprintf(out, "Local server GOMEMLIMIT %d MiB\n", r.Config.ServerMemoryMiB)
	}
	fmt.Fprintf(out, "%d verified, %d missed (%.3f%%)\n", verified, missed, 100*float64(missed)/float64(verified+missed))
	if len(p99) > 0 {
		fmt.Fprintf(out, "Across %d nonempty windows, median scheduled p99 %.1f µs, p99.9 %.1f µs, RTT p99 %.1f µs\n", len(p99), median(p99), median(p999), median(rtt))
		w := r.Windows[peak-1]
		fmt.Fprintf(out, "Worst scheduled p99 %.1f µs in window %d (lag p99 %.1f µs, RTT p99 %.1f µs, %d missed)\n", w.Total.P99, peak, w.Lag.P99, w.RTT.P99, w.Missed)
		fmt.Fprintf(out, "Slowest RTT %.1f µs in window %d\n", maxRTT, worst)
	}
	if len(total9999) > 0 {
		fmt.Fprintf(out, "Across %d windows with ≥10000 verified, median scheduled p99.99 %.1f µs, RTT p99.99 %.1f µs\n", len(total9999), median(total9999), median(rtt9999))
	}
	if tails == len(r.Windows) {
		if r.Config.Nanosleep {
			fmt.Fprintln(out, "Generator timer Linux nanosleep")
		}
		fmt.Fprintf(out, "Generator lead %s, verified ≥2 ms by largest component: worker busy %d, dispatch %d, RTT %d, busy at cutoff %d of %d missed\n", r.Config.Lead, tail.Busy, tail.Dispatch, tail.RTT, tail.MissedBusy, missed)
		late := int64(tail.Busy+tail.Dispatch+tail.RTT) + missed
		fmt.Fprintf(out, "≥2 ms or missed %d of %d scheduled (%.3f%%)\n", late, verified+missed, 100*float64(late)/float64(verified+missed))
		if len(lag999) > 0 {
			fmt.Fprintf(out, "Median window lag p99.9 %.1f µs, RTT p99.9 %.1f µs\n", median(lag999), median(rtt999))
		}
	}
	if cpuSamples == len(r.Windows) {
		fmt.Fprintf(out, "Generator CPU %.3f seconds per scheduled second\n", cpu/(float64(cpuSamples)*micros(interval)))
	}
	if verified > 0 && objects > 0 {
		fmt.Fprintf(out, "Server allocations per verified request %.1f bytes, %.2f objects\n", float64(allocated)/float64(verified), float64(objects)/float64(verified))
	}
	fmt.Fprintf(out, "Server live heap %.2f → %.2f MiB from first to last sample, GC pauses %.2f ms\n", float64(r.Windows[0].LiveBytes)/(1<<20), float64(r.Windows[len(r.Windows)-1].LiveBytes)/(1<<20), pause/1000)
	fmt.Fprintf(out, "Largest sampled live heap %.2f MiB, %d completed GC cycles\n", float64(maxLive)/(1<<20), cycles)
	if r.ServerProcs > 0 {
		var boundary, slots, client, server int64
		var analysis []float64
		for _, w := range r.Windows {
			boundary += int64(w.BoundaryMissed)
			slots += int64(w.BoundarySlots)
			client += int64(w.ClientScheduler.AtLeast1ms)
			server += int64(w.ServerScheduler.AtLeast1ms)
			analysis = append(analysis, w.AnalysisUS)
		}
		fmt.Fprintf(out, "GOMAXPROCS %d client / %d server, scheduler samples ≥1 ms %d client / %d server\n", r.Procs, r.ServerProcs, client, server)
		fmt.Fprintf(out, "First 100 ms of each window missed %d of %d starts, median analysis %.2f ms\n", boundary, slots, median(analysis)/1000)
	}
	fmt.Fprintf(out, "Verified per scheduled second %.1f\n", float64(verified)/(float64(len(r.Windows))*interval.Seconds()))
	if r.Edge != nil {
		fmt.Fprintln(out, "Independent clocks, GC overlap unavailable")
	} else if truncated {
		fmt.Fprintln(out, "GC history truncated, skipping overlap counts")
	} else {
		fmt.Fprintf(out, "%d of %d RTTs ≥ 2 ms included a server GC completion\n", hits, slow)
	}
}
