package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"shanraq.com/jethttp"
)

// Model a 16-slot dependency. During the burst another tenant holds 12 slots.
// PostgreSQL executes a real read with a controlled service time. Its results
// should only be compared to the other policy in the same profile.
type dependency struct {
	pool  *pgxpool.Pool
	slots chan struct{}
	slow  bool
}

func (d dependency) acquire(ctx context.Context) func() {
	if d.pool != nil {
		c, err := d.pool.Acquire(ctx)
		check(err)
		return c.Release
	}
	select {
	case d.slots <- struct{}{}:
		return func() { <-d.slots }
	case <-ctx.Done():
		panic(ctx.Err())
	}
}

func (d dependency) work(ctx context.Context, _ jethttp.Input) jethttp.Reply {
	v := 1
	if d.pool != nil {
		query := "SELECT 1 FROM pg_sleep(0.006)"
		if d.slow {
			query = "SELECT 1 FROM pg_sleep(0.008)"
		}
		check(d.pool.QueryRow(ctx, query).Scan(&v))
	} else {
		defer d.acquire(ctx)()
		if d.slow {
			time.Sleep(8 * time.Millisecond)
		} else {
			time.Sleep(6 * time.Millisecond)
		}
	}
	return jethttp.JSON(200, v)
}

func overload(ctx context.Context, control *channel) {
	for _, profile := range []string{"memory", "postgres"} {
		d := dependency{slots: make(chan struct{}, 16)}
		if profile == "postgres" {
			d.pool = newPool(ctx, 16)
			defer d.pool.Close()
		}
		var warm [16]func()
		for i := range warm {
			warm[i] = d.acquire(ctx)
		}
		for _, release := range warm {
			release()
		}
		trials(4, func(g *jethttp.AdaptiveLimit, suffix string) {
			runPhases(ctx, control, d, g, profile+suffix)
		})
	}
}

var (
	mode    = os.Getenv("JET_MODE")
	predict = strings.HasPrefix(mode, "predict-")
	spikes  = mode == "isolated-spikes-4-3ms" || mode == "predict-spikes"
)

// Rotate the first policy every round. For six rounds also reverse the
// rotation halfway through, covering all permutations of the three policies.
func trials(count int, run func(*jethttp.AdaptiveLimit, string)) {
	policies := []string{"fixed", "adaptive"}
	if predict {
		policies = []string{"adaptive", "wait", "predict"}
		count = 3
		if spikes {
			count = 6
		}
	} else if spikes || mode == "isolated-wait-4-3ms" {
		policies[0] = "wait"
	}
	for round := range count {
		if predict && round == 3 {
			slices.Reverse(policies)
		}
		for j := range policies {
			policy := policies[(round+j)%len(policies)]
			var g *jethttp.AdaptiveLimit
			var err error
			const target = 10 * time.Millisecond
			switch policy {
			case "fixed":
				g, err = jethttp.NewAdaptiveLimit(16, 16, target)
			case "adaptive":
				g, err = jethttp.NewAdaptiveLimit(2, 16, target)
			case "wait":
				g, err = jethttp.NewAdaptiveLimitWithWait(2, 16, target, 4, 3*time.Millisecond)
			case "predict":
				g, err = jethttp.NewPredictiveLimit(2, 16, target, 4, 3*time.Millisecond)
			}
			check(err)
			run(g, fmt.Sprintf(",%d,%s", round, policy))
		}
	}
}

func runPhases(ctx context.Context, control *channel, d dependency, g *jethttp.AdaptiveLimit, label string) {
	health := func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.JSON(200, 1) }
	// All work has drained when a phase finishes. Use a separate route
	// for the slower phase so the same limiter sees the change in service time.
	routes := append(jethttp.Resource{Get: g.Middleware(d.work)}.Routes("/work"), jethttp.Resource{Get: health}.Routes("/health")...)
	if predict && spikes {
		slow := d
		slow.slow = true
		routes = append(routes, jethttp.Resource{Get: g.Middleware(slow.work)}.Routes("/slow")...)
	}
	serveTrial(ctx, routes, func(port int) {
		if spikes {
			control.phase(port, label+",spikes", g, 1000, 2, d.pool)
			if predict {
				control.phase(port, label+",slower", g, 1000, 2, d.pool)
			}
			return
		}
		control.phase(port, label+",normal", g, 1000, 2, d.pool)
		var reserved [12]func()
		for i := range reserved {
			reserved[i] = d.acquire(ctx)
		}
		control.phase(port, label+",burst", g, 1200, 4, d.pool)
		for _, release := range reserved {
			release()
		}
		control.phase(port, label+",recovery", g, 1000, 3, d.pool)
	})
	if len(d.slots) != 0 || (d.pool != nil && d.pool.Stat().AcquiredConns() != 0) {
		panic("dependency leak")
	}
}

func percentile(d []time.Duration, permille int) int64 {
	return d[(len(d)*permille-1)/1000].Microseconds()
}

// Reuse successful connections without queuing arrivals behind a client
// pool. A busy reply closes the socket. Never replay a failed request.
type loadClient struct {
	addr string
	idle chan net.Conn
}

func (p *loadClient) work(request string) bool {
	var c net.Conn
	select {
	case c = <-p.idle:
	default:
		var err error
		c, err = net.DialTimeout("tcp", p.addr, 3*time.Second)
		check(err)
	}
	check(c.SetDeadline(time.Now().Add(2 * time.Second)))
	_, err := io.WriteString(c, request)
	check(err)
	r := bufio.NewReader(io.LimitReader(c, 4096))
	status, err := r.ReadString('\n')
	check(err)
	var retry, closing, length bool
	for {
		line, err := r.ReadString('\n')
		check(err)
		if line == "\r\n" {
			break
		}
		switch line {
		case "Retry-After: 1\r\n":
			retry = true
		case "Connection: close\r\n":
			closing = true
		case "Content-Length: 1\r\n":
			length = true
		}
	}
	if strings.HasPrefix(status, "HTTP/1.1 503 ") {
		defer c.Close()
		body, err := io.ReadAll(r)
		check(err)
		if !retry || !closing || string(body) != `{"error":"busy"}` {
			panic("invalid overload response")
		}
		return false
	}
	v, err := r.ReadByte()
	check(err)
	if !strings.HasPrefix(status, "HTTP/1.1 200 ") || v != '1' || !length || closing {
		panic("invalid success response")
	}
	select {
	case p.idle <- c:
	default:
		c.Close()
	}
	return true
}

// Schedule against absolute arrival times. Include dispatch lag in client
// latency and keep rejected responses out of successful percentiles.
func (control *channel) measure(client *loadClient, job phaseJob) {
	label, rate, seconds, before := job.Label, job.Rate, job.Seconds, job.Before
	times := make([]time.Duration, rate*seconds)
	lag := make([]time.Duration, len(times))
	request := "GET /work/1 HTTP/1.1\r\nHost: example.test\r\n\r\n"
	if strings.HasSuffix(label, ",slower") {
		request = "GET /slow/1 HTTP/1.1\r\nHost: example.test\r\n\r\n"
	}
	start := time.Now()
	var wg sync.WaitGroup
	for i := range times {
		at := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
		if spikes {
			// Same 1,000 arrivals/s, grouped into 16 + 4 every 20 ms.
			at = start.Add(time.Duration(i/20) * 20 * time.Millisecond)
			if i%20 >= 16 {
				at = at.Add(5 * time.Millisecond)
			}
		}
		time.Sleep(time.Until(at))
		wg.Go(func() {
			lag[i] = time.Since(at)
			if client.work(request) {
				times[i] = time.Since(at)
			}
		})
		if i%50 == 0 {
			wg.Go(func() {
				if probe(client.addr, "health") != 200 {
					panic("health unavailable")
				}
			})
		}
	}
	wg.Wait()
	after := control.finish()
	success, fast, early, streak, stable := 0, 0, 0, 0, -1
	for i, elapsed := range times {
		if elapsed == 0 {
			if i < rate/4 {
				early++
			}
			streak = 0
		} else {
			streak++
			if streak == 100 && stable < 0 {
				stable = (i + 1) * 1000 / rate
			}
		}
		if elapsed > 0 {
			times[success] = elapsed
			success++
			if elapsed <= 12*time.Millisecond {
				fast++
			}
		}
	}
	if success == 0 || after.Active != 0 || after.Waiting != 0 || after.Admitted-before.Admitted != uint64(success) || after.Rejected-before.Rejected != uint64(len(times)-success) {
		panic("admission accounting mismatch")
	}
	ok := times[:success]
	slices.Sort(ok)
	slices.Sort(lag)
	fmt.Printf("%s,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d", label, len(times), success, len(times)-success, fast, percentile(ok, 990), percentile(ok, 999), len(times)/50, after.Limit, after.Increases-before.Increases, after.Decreases-before.Decreases, percentile(lag, 990))
	// The recovery indices assume evenly spaced arrivals.
	if !spikes {
		fmt.Printf(",%d,%d", early, stable)
	}
	fmt.Printf(",%d,%d,%d", after.RejectedAtMax-before.RejectedAtMax, after.AdmittedAfterWait-before.AdmittedAfterWait, after.RejectedByPrediction-before.RejectedByPrediction)
	after.printPool()
	fmt.Println()
}
