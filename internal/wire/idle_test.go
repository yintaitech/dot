package wire

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestIdleGuardBlockedReadAndWrite(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "write"}[write], func(t *testing.T) {
			g := NewIdleGuard(context.Background(), 30*time.Millisecond)
			defer g.Stop()
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			stop := context.AfterFunc(g.Context(), func() { r.Close(); w.Close() })
			defer stop()
			var err error
			if write {
				_, err = g.Writer(w).Write([]byte("stalled"))
			} else {
				_, err = g.Reader(r).Read(make([]byte, 1))
			}
			if !errors.Is(err, ErrInactivity) || !errors.Is(g.Finish(), ErrInactivity) {
				t.Fatal("blocked I/O not canceled", err)
			}
		})
	}
}

func TestIdleGuardProgressAndIrreversibleDeadline(t *testing.T) {
	g := NewIdleGuard(context.Background(), time.Hour)
	defer g.Stop()
	g.mu.Lock()
	g.deadline = time.Now().Add(10 * time.Second)
	g.mu.Unlock()
	g.progress(1)
	g.expire()
	if g.Context().Err() != nil {
		t.Fatal("progress did not extend deadline")
	}
	g.mu.Lock()
	g.deadline = time.Now().Add(-time.Second)
	g.mu.Unlock()
	g.progress(1)
	if !errors.Is(context.Cause(g.Context()), ErrInactivity) {
		t.Fatal("late progress resurrected canceled exchange")
	}
	g.progress(1)
	if !errors.Is(g.Finish(), ErrInactivity) {
		t.Fatal("late progress erased cancellation")
	}
}

func TestIdleGuardParentAndFinish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g := NewIdleGuard(ctx, time.Hour)
	defer g.Stop()
	cancel()
	if !errors.Is(g.Finish(), context.Canceled) {
		t.Fatal("parent cancellation lost")
	}
	ok := NewIdleGuard(context.Background(), time.Hour)
	defer ok.Stop()
	if err := ok.Finish(); err != nil {
		t.Fatal(err)
	}
}
