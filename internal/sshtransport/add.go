package sshtransport

import (
	"context"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/wire"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func RunAdd(ctx context.Context, p Profile, q wire.AddRequest, stage string) (wire.AddReceipt, error) {
	var zero wire.AddReceipt
	if !p.AllowsOriginal(q.Original) || q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID || q.Owner != p.PrincipalID || !safePath(stage) {
		return zero, ErrAuthority
	}
	dir, release, e := newTransferScratch(stage)
	if e != nil {
		return zero, e
	}
	defer release()
	known := filepath.Join(dir, "known_hosts")
	if e = os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); e != nil {
		return zero, e
	}
	args, e := p.sshArgs(known)
	if e != nil {
		return zero, e
	}
	ctx, cancel := context.WithTimeout(ctx, 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	cmd := exec.CommandContext(idle.Context(), "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stderr = io.Discard
	in, e := cmd.StdinPipe()
	if e != nil {
		return zero, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return zero, e
	}
	in, out = idle.Writer(e4metrics.TransportWriter(in)), idle.Reader(e4metrics.TransportReader(out))
	if e = cmd.Start(); e != nil {
		in.Close()
		out.Close()
		return zero, e
	}
	var receipt wire.AddReceipt
	e = func() error {
		if e := wire.WriteHello(in); e != nil {
			return e
		}
		id, e := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if e != nil || id.PrincipalID != p.PrincipalID {
			return ErrAuthority
		}
		if e = wire.WriteAddRequest(in, q); e != nil {
			return e
		}
		if e = in.Close(); e != nil {
			return e
		}
		receipt, e = wire.ReadAddReceipt(out, q)
		return e
	}()
	if e = finishExchange(ctx, cancel, idle, cmd, in, out, e); e != nil {
		return zero, e
	}
	return receipt, nil
}
