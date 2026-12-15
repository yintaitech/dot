package wire

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

const IdleTimeout = 60 * time.Second

var ErrInactivity = errors.New("TRANSPORT_INACTIVITY")

// IdleGuard measures protocol byte progress, not SSH keepalives.
// Cancellation is irreversible; the owner must close pipes or kill its
// subprocess on cancellation to unblock pending I/O.
type IdleGuard struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	mu       sync.Mutex
	timer    *time.Timer
	deadline time.Time
	timeout  time.Duration
	stopped  bool
}

func NewIdleGuard(parent context.Context, timeout time.Duration) *IdleGuard {
	ctx, cancel := context.WithCancelCause(parent)
	g := &IdleGuard{ctx: ctx, cancel: cancel, timeout: timeout}
	g.mu.Lock()
	g.deadline = time.Now().Add(timeout)
	g.timer = time.AfterFunc(timeout, g.expire)
	g.mu.Unlock()
	return g
}

func (g *IdleGuard) Context() context.Context { return g.ctx }

func (g *IdleGuard) expire() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped || g.ctx.Err() != nil {
		return
	}
	if remaining := time.Until(g.deadline); remaining > 0 {
		// A previously dispatched callback must not expire a session
		// whose last positive progress was more recent.
		g.timer.Reset(remaining)
		return
	}
	g.cancel(ErrInactivity)
}

func (g *IdleGuard) progress(n int) {
	if n <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped || g.ctx.Err() != nil {
		return
	}
	if !time.Now().Before(g.deadline) {
		g.cancel(ErrInactivity)
		return
	}
	g.deadline = time.Now().Add(g.timeout)
	g.timer.Reset(g.timeout)
}

func (g *IdleGuard) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
	g.timer.Stop()
	g.cancel(context.Canceled)
}

// Finish checks the deadline even if its callback has not yet run.
// It never turns a canceled exchange into success.
func (g *IdleGuard) Finish() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.stopped && g.ctx.Err() == nil && !time.Now().Before(g.deadline) {
		g.cancel(ErrInactivity)
	}
	g.stopped = true
	g.timer.Stop()
	return context.Cause(g.ctx)
}

type idleReader struct {
	io.ReadCloser
	g *IdleGuard
}

func (r idleReader) Read(p []byte) (int, error) {
	if err := context.Cause(r.g.ctx); err != nil {
		return 0, err
	}
	n, err := r.ReadCloser.Read(p)
	r.g.progress(n)
	if cause := context.Cause(r.g.ctx); cause != nil {
		return n, cause
	}
	return n, err
}

type idleWriter struct {
	io.WriteCloser
	g *IdleGuard
}

func (w idleWriter) Write(p []byte) (int, error) {
	if err := context.Cause(w.g.ctx); err != nil {
		return 0, err
	}
	n, err := w.WriteCloser.Write(p)
	w.g.progress(n)
	if cause := context.Cause(w.g.ctx); cause != nil {
		return n, cause
	}
	return n, err
}

func (g *IdleGuard) Reader(r io.ReadCloser) io.ReadCloser { return idleReader{r, g} }

func (g *IdleGuard) Writer(w io.WriteCloser) io.WriteCloser { return idleWriter{w, g} }
