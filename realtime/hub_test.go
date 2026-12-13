package realtime

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestReplayAndBackpressure(t *testing.T) {
	h := New(t.Context(), Options{Queue: 1, History: 2, MaxConnections: 2, MaxBytes: 8})
	c := h.Channel("orders", Public)
	slow, first, _ := c.subscribe("")
	fast, _, _ := c.subscribe("")
	if _, _, err := c.subscribe(""); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	if err := c.Publish("too large"); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := c.Publish(i); err != nil {
			t.Fatal(err)
		}
		if got := <-fast.queue; got.id != c.id(uint64(i)) {
			t.Fatal(got)
		}
	}
	select {
	case <-slow.done:
	default:
		t.Fatal("slow consumer still active")
	}
	if stats := h.Stats(); stats.Slow != 1 || stats.Published != 3 || stats.Rejected != 1 {
		t.Fatal(stats)
	}
	c.release(slow)
	c.release(fast)
	for _, id := range []string{first[0].id, c.id(4), "invalid", h.Channel("other", Public).id(2)} {
		s, history, err := c.subscribe(id)
		if err != nil || len(history) != 1 || !bytes.Contains(history[0].wire, []byte(`"type":"reset"`)) {
			t.Fatal(history, err)
		}
		c.release(s)
	}
	s, history, err := c.subscribe(c.id(1))
	if err != nil || len(history) != 3 || history[1].id != c.id(2) || history[2].id != c.id(3) {
		t.Fatal(history, err)
	}
	h.Close()
	if err := c.Publish(4); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, _, err := c.subscribe(""); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	c.release(s)
	if h.Stats().Active != 0 {
		t.Fatal(h.Stats())
	}
}

func TestConcurrentPublish(t *testing.T) {
	h := New(t.Context(), Options{Queue: 400})
	c := h.Channel("orders", Public)
	s, _, _ := c.subscribe("")
	defer c.release(s)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 100 {
				if err := c.Publish(i); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if len(s.queue) != 400 {
		t.Fatal(len(s.queue))
	}
	for i := range 400 {
		if (<-s.queue).id != c.id(uint64(i+1)) {
			t.Fatal("event order")
		}
	}
}

func BenchmarkBroadcast(b *testing.B) {
	for _, n := range []int{1, 100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			h := New(b.Context(), Options{Queue: 1})
			c := h.Channel("orders", Public)
			listeners := make([]*subscriber, n)
			for i := range listeners {
				listeners[i], _, _ = c.subscribe("")
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := c.Publish("paid"); err != nil {
					b.Fatal(err)
				}
				for _, s := range listeners {
					<-s.queue
				}
			}
		})
	}
}
