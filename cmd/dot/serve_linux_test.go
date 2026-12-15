//go:build linux

package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

func TestPollableStdioCancellation(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	f, err := pollableStdio(r)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g := wire.NewIdleGuard(context.Background(), 30*time.Millisecond)
	defer g.Stop()
	stop := context.AfterFunc(g.Context(), func() { f.Close() })
	defer stop()
	_, err = g.Reader(f).Read(make([]byte, 1))
	if !errors.Is(err, wire.ErrInactivity) {
		t.Fatal("inherited pipe did not cancel", err)
	}
}
