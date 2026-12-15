package sshtransport

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// RunRecovery sends one explicit original-key query or resolution.
func RunRecovery(ctx context.Context, p Profile, q wire.RecoveryRequest, stage string) (wire.RecoveryEnd, error) {
	var zero wire.RecoveryEnd
	active, err := p.Binding()
	if err != nil || !p.AllowsOriginal(q.Original) || !safePath(stage) || q.AuthorityID != p.AuthorityID {
		return zero, ErrAuthority
	}
	q.AuthorityID, q.ActivationID = p.AuthorityID, p.ActivationID
	dir, err := os.MkdirTemp(stage, "dot-recovery-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(dir)
	known := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); err != nil {
		return zero, err
	}
	args, err := p.sshArgs(known)
	if err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(ctx, 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	cmd := exec.CommandContext(idle.Context(), "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return zero, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return zero, err
	}
	in, out = idle.Writer(in), idle.Reader(out)
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return zero, err
	}
	read := func() (wire.RecoveryEnd, error) {
		if err := wire.WriteHello(in); err != nil {
			return zero, err
		}
		id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if err != nil || id.PrincipalID != p.PrincipalID {
			return zero, ErrAuthority
		}
		if err := wire.WriteRecoveryRequest(in, q); err != nil {
			return zero, err
		}
		if err := in.Close(); err != nil {
			return zero, err
		}
		return wire.ReadRecoveryEnd(out, q, active)
	}
	s, exchangeErr := read()
	if exchangeErr != nil {
		cancel()
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if err := idle.Finish(); errors.Is(err, wire.ErrInactivity) {
		return zero, err
	}
	if exchangeErr != nil {
		return zero, exchangeErr
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if waitErr != nil {
		return zero, waitErr
	}
	return s, nil
}
