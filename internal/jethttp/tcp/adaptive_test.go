package tcp

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestGroupedRequestBudgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ids := requestIDs{parent: context.Background()}
		for range 10 {
			ids.next()
		}
		old := ids.scope(time.Second)
		defer old.finish()
		ch := old.Done()
		time.Sleep(900 * time.Millisecond)
		ids.next()
		next := ids.scope(time.Second)
		defer next.finish()
		d, ok := next.Deadline()
		if !ok || time.Until(d) != time.Second || old.group != next.group {
			t.Fatal("second request lost part of its budget")
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		select {
		case <-ch:
		default:
			t.Fatal("timer did not fire")
		}
		if old.Err() != context.DeadlineExceeded || next.Err() != nil {
			t.Fatal("request deadlines leaked across scopes")
		}
		ids.next()
		huge := ids.scope(math.MaxInt64)
		defer huge.finish()
		if deadline, _ := huge.Deadline(); !deadline.Equal(time.Now().Add(math.MaxInt64)) || huge.Err() != nil {
			t.Fatal("deadline overflow")
		}
		time.Sleep(900 * time.Millisecond)
		if next.Err() != context.DeadlineExceeded || context.Cause(next) != context.DeadlineExceeded {
			t.Fatal("poll lost timeout")
		}
	})
}

func TestAdaptiveFrameRetention(t *testing.T) {
	var f encoder
	now := time.Now()
	id := strings.Repeat("A", idLength)
	small := Reply{Status: 204, ID: id}
	large := Reply{Status: 200, ID: id, Body: bytes.Repeat([]byte("x"), 64<<10)}
	send := func(r Reply) {
		b := f.encodeAt(r, "", false, now)
		if len(b) == 0 || !bytes.HasSuffix(b, r.Body) {
			t.Fatal("broken response")
		}
		f.afterWrite()
	}
	send(large)
	peak := cap(f.data)
	for range 7 {
		send(small)
	}
	send(large)
	for range 7 {
		send(small)
	}
	if cap(f.data) != peak {
		t.Fatal("capacity lost during burst")
	}
	send(small)
	if cap(f.data) != 0 {
		t.Fatal("oversized backing array retained")
	}
	send(small)
	if cap(f.data) > 512 {
		t.Fatal("small response failed to return to initial capacity")
	}
	for range 3 {
		send(large)
		for range 127 {
			send(small)
		}
		if cap(f.data) != peak {
			t.Fatal("repeated allocation on mixed traffic")
		}
	}
	send(small)
	if cap(f.data) != 0 {
		t.Fatal("did not trim after extended quiet period")
	}
}

func BenchmarkFrameRetention(b *testing.B) {
	id := strings.Repeat("A", idLength)
	small := Reply{Status: 204, ID: id}
	large := Reply{Status: 200, ID: id, Body: bytes.Repeat([]byte("x"), 64<<10)}
	now := time.Now()
	for _, tc := range []struct {
		name     string
		interval int
	}{{"isolated", 0}, {"burst", 4}, {"periodic", 16}} {
		b.Run(tc.name, func(b *testing.B) {
			var f encoder
			f.encodeAt(large, "", false, now)
			f.afterWrite()
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				i++
				r := small
				if tc.interval > 0 && i%tc.interval == 0 {
					r = large
				}
				f.encodeAt(r, "", false, now)
				f.afterWrite()
			}
			b.ReportMetric(float64(cap(f.data)), "retained-B")
		})
	}
}

// Observe capacity at the socket boundary, including complete read batches.
type frameConn struct {
	batchConn
	capacities []int
}

func (c *frameConn) Write(b []byte) (int, error) {
	c.capacities = append(c.capacities, cap(b))
	return c.batchConn.Write(b)
}

func TestAdaptivePipelineWrites(t *testing.T) {
	large := JSON(200, strings.Repeat("a", (64<<10)-2))
	small := JSON(200, "ok")
	h := func(_ context.Context, in Input) Reply {
		if string(in.Param) == "2" {
			return large
		}
		return small
	}
	s, err := NewBackend(Options{Host: "example.test", AllowAnonymous: true, BatchReads: true, Polling: true}, Resource{Get: h}.Routes("/items"))
	if err != nil {
		t.Fatal(err)
	}
	c := new(frameConn)
	big := strings.Replace(readOne, "items/1", "items/2", 1)
	c.input = []string{big}
	for range 9 {
		c.input = append(c.input, readOne+readOne)
	}
	c.input = append(c.input, big)
	s.serveConn(t.Context(), c, &connection{})
	if len(c.writes) != 11 || !strings.HasSuffix(c.writes[0], string(large.Body)) || !strings.HasSuffix(c.writes[10], string(large.Body)) {
		t.Fatal("lost large responses or read groups")
	}
	for i := 1; i <= 9; i++ {
		if strings.Count(c.writes[i], `"ok"`) != 2 || (c.capacities[i] > 16<<10) != (i <= 8) {
			t.Fatalf("write %d: unexpected payload or trim, capacities %v", i, c.capacities)
		}
	}
	t.Logf("write capacities in bytes: %v", c.capacities)
}
