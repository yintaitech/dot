package sshtransport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

type DetailData struct {
	Result wire.DetailResult
	Bytes  []byte
}

// RunDetail performs one pinned, read-only exchange. Bytes are returned
// only after exact detail, optional content, END, EOF and process exit.
func RunDetail(ctx context.Context, p Profile, original string, q wire.DetailRequest, stage string) (DetailData, error) {
	var zero DetailData
	b, err := p.Binding()
	if err != nil || b != original || !safePath(stage) || q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return zero, ErrAuthority
	}
	dir, err := os.MkdirTemp(stage, "dot-detail-")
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
	read := func() (DetailData, error) {
		if err := wire.WriteHello(in); err != nil {
			return zero, err
		}
		id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if err != nil || id.PrincipalID != p.PrincipalID {
			return zero, ErrAuthority
		}
		if err := wire.WriteDetailRequest(in, q); err != nil {
			return zero, err
		}
		if err := in.Close(); err != nil {
			return zero, err
		}
		first, err := wire.ReadFrame(out)
		if err != nil {
			return zero, err
		}
		if first.Type == wire.Error {
			if wire.RequireEOF(out) != nil {
				return zero, wire.ErrProtocol
			}
			return zero, wire.ReadDetailError(first, q.Operation)
		}
		var prefix bytes.Buffer
		if err := wire.WriteFrame(&prefix, first); err != nil {
			return zero, err
		}
		r, data, err := wire.ReceiveDetail(io.MultiReader(&prefix, out), q)
		if err != nil {
			return zero, err
		}
		return DetailData{Result: r, Bytes: data}, nil
	}
	r, err := read()
	if err != nil {
		cancel()
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if err := idle.Finish(); errors.Is(err, wire.ErrInactivity) {
		return zero, err
	}
	if err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if waitErr != nil {
		return zero, waitErr
	}
	return r, nil
}
