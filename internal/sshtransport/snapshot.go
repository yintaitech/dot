package sshtransport

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/wire"
)

func exchangeSnapshot(in io.WriteCloser, out io.Reader, p Profile, q wire.SnapshotRequest, reuse ...map[binding.Digest][]byte) (wire.SnapshotData, error) {
	var zero wire.SnapshotData
	if q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return zero, ErrAuthority
	}
	if err := wire.WriteHello(in); err != nil {
		return zero, err
	}
	id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
	if err != nil || id.PrincipalID != p.PrincipalID {
		return zero, ErrAuthority
	}
	if err := wire.WriteSnapshotRequest(in, q); err != nil {
		return zero, err
	}
	if q.BaseManifest != "" {
		if len(reuse) != 1 {
			return zero, wire.ErrProtocol
		}
		return wire.ReceiveIncrementalSnapshot(out, in, q, reuse[0])
	}
	if len(reuse) != 0 {
		return zero, wire.ErrProtocol
	}
	if err := in.Close(); err != nil {
		return zero, err
	}
	return wire.ReceiveSnapshot(out, q)
}

// RunSnapshot returns complete private verified bytes only after pinned
// SSH authentication, typed handshake, verified END/EOF and process exit.
// The caller must still validate workspace registration and local intent.
func RunSnapshot(ctx context.Context, p Profile, originalBinding string, q wire.SnapshotRequest, trustedStageDir string) (wire.SnapshotData, error) {
	return runSnapshot(ctx, p, originalBinding, q, trustedStageDir)
}

func RunIncrementalSnapshot(ctx context.Context, p Profile, originalBinding string, q wire.SnapshotRequest, trustedStageDir string, reuse map[binding.Digest][]byte) (wire.SnapshotData, error) {
	if q.BaseManifest == "" {
		return wire.SnapshotData{}, wire.ErrProtocol
	}
	return runSnapshot(ctx, p, originalBinding, q, trustedStageDir, reuse)
}

func runSnapshot(ctx context.Context, p Profile, originalBinding string, q wire.SnapshotRequest, trustedStageDir string, reuse ...map[binding.Digest][]byte) (wire.SnapshotData, error) {
	var zero wire.SnapshotData
	binding, err := p.Binding()
	if err != nil || binding != originalBinding || !safePath(trustedStageDir) ||
		q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return zero, ErrAuthority
	}
	dir, err := os.MkdirTemp(trustedStageDir, "dot-ssh-")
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
	data, exchangeErr := exchangeSnapshot(in, out, p, q, reuse...)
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
	return data, nil
}
