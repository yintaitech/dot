package sshtransport

import (
	"bytes"
	"context"
	"errors"
	"github.com/yintaitech/dot/internal/e4metrics"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// exchangeLog is a single-command protocol exchange on an already pinned
// transport. Closing stdin is the request boundary. No stage is published
// here; the caller must also check the transport exit status.
func exchangeLog(in io.WriteCloser, out io.Reader, stage io.ReadWriteSeeker, p Profile, q wire.LogRequest) (wire.LogCompletion, error) {
	if q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return wire.LogCompletion{}, ErrAuthority
	}
	if err := wire.WriteHello(in); err != nil {
		return wire.LogCompletion{}, err
	}
	id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
	if err != nil || id.PrincipalID != p.PrincipalID {
		return wire.LogCompletion{}, ErrAuthority
	}
	if err = wire.WriteLogRequest(in, q); err != nil {
		return wire.LogCompletion{}, err
	}
	if err = in.Close(); err != nil {
		return wire.LogCompletion{}, err
	}
	first, err := wire.ReadFrame(out)
	if err != nil {
		return wire.LogCompletion{}, err
	}
	if first.Type == wire.Error {
		if wire.RequireEOF(out) != nil {
			return wire.LogCompletion{}, wire.ErrProtocol
		}
		return wire.LogCompletion{}, wire.ReadLogError(first)
	}
	var replay bytes.Buffer
	if err := wire.WriteFrame(&replay, first); err != nil {
		return wire.LogCompletion{}, err
	}
	out = io.MultiReader(&replay, out)
	spec, err := wire.ReceiveStream(out, stage, "log_items", wire.MaxSpool)
	if err != nil {
		return wire.LogCompletion{}, err
	}
	if _, err = stage.Seek(0, io.SeekStart); err != nil {
		return wire.LogCompletion{}, err
	}
	end, err := wire.DecodeLogItems(stage, q, spec)
	if err != nil {
		return wire.LogCompletion{}, err
	}
	if err = wire.ReadLogEnd(out, q, end); err != nil {
		return wire.LogCompletion{}, err
	}
	_, err = stage.Seek(0, io.SeekStart)
	return end, err
}

// RunLog is internal and read-only. trustedStageDir is an operator/Harness
// controlled private directory. The returned file is unlinked, positioned
// at the beginning, and owned by the caller, who must close it.
// No same-lineage successor is accepted in this slice.
func RunLog(ctx context.Context, p Profile, originalBinding string, q wire.LogRequest, trustedStageDir string) (*os.File, wire.LogCompletion, error) {
	if !p.AllowsOriginal(originalBinding) || !safePath(trustedStageDir) ||
		q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return nil, wire.LogCompletion{}, ErrAuthority
	}
	dir, release, err := newTransferScratch(trustedStageDir)
	if err != nil {
		return nil, wire.LogCompletion{}, err
	}
	defer release()
	known := filepath.Join(dir, "known_hosts")
	if err = os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); err != nil {
		return nil, wire.LogCompletion{}, err
	}
	args, err := p.sshArgs(known)
	if err != nil {
		return nil, wire.LogCompletion{}, err
	}
	stage, err := os.CreateTemp(dir, "log-")
	if err != nil {
		return nil, wire.LogCompletion{}, err
	}
	keep := false
	defer func() {
		if !keep {
			stage.Close()
		}
	}()
	if err = os.Remove(stage.Name()); err != nil {
		return nil, wire.LogCompletion{}, err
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
		return nil, wire.LogCompletion{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, wire.LogCompletion{}, err
	}
	in, out = idle.Writer(e4metrics.TransportWriter(in)), idle.Reader(e4metrics.TransportReader(out))
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, wire.LogCompletion{}, err
	}
	end, exchangeErr := exchangeLog(in, out, stage, p, q)
	if exchangeErr != nil {
		cancel()
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if err := idle.Finish(); errors.Is(err, wire.ErrInactivity) {
		return nil, wire.LogCompletion{}, err
	}
	if exchangeErr != nil {
		return nil, wire.LogCompletion{}, exchangeErr
	}
	if err := ctx.Err(); err != nil {
		return nil, wire.LogCompletion{}, err
	}
	if waitErr != nil {
		return nil, wire.LogCompletion{}, waitErr
	}
	keep = true
	return stage, end, nil
}
