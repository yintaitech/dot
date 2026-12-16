package sshtransport

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/wire"
)

// RunARM performs exactly one pinned operation. sent is conservatively true
// once request transmission is attempted: a failure then cannot prove refusal.
func RunARM(ctx context.Context, p Profile, q wire.ARMRequest, stage string, management bool) (result wire.ARMResult, sent bool, err error) {
	if _, err = p.Binding(); err != nil || q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID || !q.Valid() || !safePath(stage) {
		return result, false, ErrAuthority
	}
	if management != (p.User == "dot-admin") || (!management && q.Operation != "arm_status") {
		return result, false, ErrAuthority
	}
	dir, release, err := newTransferScratch(stage)
	if err != nil {
		return result, false, err
	}
	defer release()
	known := filepath.Join(dir, "known_hosts")
	if err = os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); err != nil {
		return result, false, err
	}
	command := "/opt/dot/bin/dot serve"
	if management {
		command = "/opt/dot/bin/dot serve-management"
	}
	args, err := p.sshArgsFor(known, command)
	if err != nil {
		return result, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	cmd := exec.CommandContext(idle.Context(), "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		return result, false, err
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return result, false, err
	}
	defer output.Close()
	if err = cmd.Start(); err != nil {
		return result, false, err
	}
	in, out := idle.Writer(e4metrics.TransportWriter(input)), idle.Reader(e4metrics.TransportReader(output))
	exchange := func() (wire.ARMResult, error) {
		if x := wire.WriteHello(in); x != nil {
			return result, x
		}
		id, x := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if x != nil || id.PrincipalID != p.PrincipalID {
			return result, ErrAuthority
		}
		sent = true
		if x = wire.WriteARMRequest(in, q); x != nil {
			return result, x
		}
		if x = in.Close(); x != nil {
			return result, x
		}
		r, x := wire.ReceiveARMResult(out, q, id)
		if x != nil {
			return result, x
		}
		if r.Remote != nil && (r.Remote.Lane == "management") != management {
			return result, ErrAuthority
		}
		return r, nil
	}
	r, x := exchange()
	if x != nil {
		cancel()
		input.Close()
		output.Close()
	}
	waitErr := cmd.Wait()
	if x != nil {
		return result, sent, x
	}
	if waitErr != nil {
		return result, sent, waitErr
	}
	if err = idle.Finish(); err != nil {
		return result, sent, err
	}
	if err = ctx.Err(); err != nil {
		return result, sent, err
	}
	return r, sent, nil
}
