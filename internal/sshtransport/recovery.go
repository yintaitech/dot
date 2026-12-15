package sshtransport

import (
	"context"
	"github.com/yintaitech/dot/internal/e4metrics"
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
	dir, release, err := newTransferScratch(stage)
	if err != nil {
		return zero, err
	}
	defer release()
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
	in, out = idle.Writer(e4metrics.TransportWriter(in)), idle.Reader(e4metrics.TransportReader(out))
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
	if err := finishExchange(ctx, cancel, idle, cmd, in, out, exchangeErr); err != nil {
		return zero, err
	}
	return s, nil
}
