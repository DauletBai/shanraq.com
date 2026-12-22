package admission

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBorrowAndCancel(t *testing.T) {
	g := New(1)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	take := func(read bool) Permit {
		p, err := g.Enter(ctx, read)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := take(false)
	take(false).Release()
	read := take(true)
	short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if _, err := g.Enter(short, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting writer: %v", err)
	}
	first.Release()
	take(false).Release()
	read.Release()
	if _, err := g.Enter(short, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if len(g.writers) != 0 || g.readers.Load() != 0 {
		t.Fatal("permit leaked")
	}
}

func TestWakeWriter(t *testing.T) {
	g := New(1)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	read, _ := g.Enter(ctx, true)
	defer read.Release()
	first, _ := g.Enter(ctx, false)
	done := make(chan error, 1)
	go func() { p, err := g.Enter(ctx, false); p.Release(); done <- err }()
	select {
	case <-time.After(5 * time.Millisecond):
	case <-done:
		t.Fatal("over capacity")
	}
	first.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
