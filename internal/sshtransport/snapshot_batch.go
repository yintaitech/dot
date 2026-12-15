package sshtransport

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/wire"
)

type BatchInput func(int) (wire.BatchMember, map[binding.Digest][]byte, error)
type BatchResult struct {
	Member wire.BatchMember
	Data   wire.SnapshotData
}

// Read only one base at a time. Fully verified results stay private until
// outer completion and successful process exit; at most the batch budget.
func RunSnapshotBatch(ctx context.Context, p Profile, original, stage string, h wire.BatchHeader, count int, next BatchInput) ([]BatchResult, error) {
	if !p.AllowsOriginal(original) || !safePath(stage) || h.Authority != p.AuthorityID || h.Activation != p.ActivationID || h.Principal != p.PrincipalID || count < 1 || count > wire.MaxBatchMembers || next == nil {
		return nil, ErrAuthority
	}
	dir, release, e := newTransferScratch(stage)
	if e != nil {
		return nil, e
	}
	defer release()
	known := filepath.Join(dir, "known_hosts")
	if e = os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); e != nil {
		return nil, e
	}
	args, e := p.sshArgs(known)
	if e != nil {
		return nil, e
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
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, e
	}
	in, out = idle.Writer(e4metrics.TransportWriter(in)), idle.Reader(e4metrics.TransportReader(out))
	if e = cmd.Start(); e != nil {
		in.Close()
		out.Close()
		return nil, e
	}
	result, e := exchangeBatch(in, out, p, h, count, next)
	if e = finishExchange(ctx, cancel, idle, cmd, in, out, e); e != nil {
		return nil, e
	}
	return result, nil
}
func exchangeBatch(in io.WriteCloser, out io.Reader, p Profile, h wire.BatchHeader, count int, next BatchInput) ([]BatchResult, error) {
	if e := wire.WriteHello(in); e != nil {
		return nil, e
	}
	id, e := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
	if e != nil || !h.Matches(id) {
		return nil, ErrAuthority
	}
	budget := &wire.BatchBudget{}
	in = budget.WriteCloser(in)
	out = budget.Reader(out)
	if e = wire.WriteBatchHeader(in, h); e != nil {
		return nil, e
	}
	if e = wire.ReadBatchAccept(out, h); e != nil {
		return nil, e
	}
	result := []BatchResult{}
	for i := 0; i < count && budget.CanNext(); i++ {
		m, reuse, e := next(i)
		if e != nil {
			return nil, e
		}
		var reuseBytes uint64
		for _, data := range reuse {
			if uint64(len(data)) > m.BaseBytes-reuseBytes {
				return nil, wire.ErrProtocol
			}
			reuseBytes += uint64(len(data))
		}
		if e = budget.Admit(h, m); e != nil {
			return nil, e
		}
		if e = wire.WriteBatchMember(in, m); e != nil {
			return nil, e
		}
		v, e := wire.ReceiveBatchSnapshot(out, in, m, reuse, budget)
		if e != nil {
			return nil, e
		}
		result = append(result, BatchResult{m, v})
	}
	if len(result) == 0 {
		return nil, wire.ErrProtocol
	}
	if e = wire.WriteBatchFinish(in, h, budget); e != nil {
		return nil, e
	}
	if e = in.Close(); e != nil {
		return nil, e
	}
	if e = wire.ReadBatchEnd(out, h, budget); e != nil {
		return nil, e
	}
	return result, nil
}
