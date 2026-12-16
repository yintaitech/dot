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

// RunCatalog performs one pinned, scoped exchange. Bytes are returned
// only after exact typed result, END, EOF and process exit.
func RunCatalog(ctx context.Context, p Profile, original string, q wire.CatalogRequest, stage string) (wire.CatalogResult, error) {
	var zero wire.CatalogResult
	_, err := p.Binding()
	if err != nil || !p.AllowsOriginal(original) || !safePath(stage) || q.AuthorityID != p.AuthorityID || q.ActivationID != p.ActivationID {
		return zero, ErrAuthority
	}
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
	read := func() (wire.CatalogResult, error) {
		if err := wire.WriteHello(in); err != nil {
			return zero, err
		}
		id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if err != nil || id.PrincipalID != p.PrincipalID {
			return zero, ErrAuthority
		}
		if err := wire.WriteCatalogRequest(in, q); err != nil {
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
			return zero, wire.ReadCatalogError(first, q)
		}
		var prefix bytes.Buffer
		if err := wire.WriteFrame(&prefix, first); err != nil {
			return zero, err
		}
		source := io.MultiReader(&prefix, out)
		if q.Operation == "repository_catalog" {
			stage, err := os.OpenFile(filepath.Join(dir, "catalog"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
			if err != nil {
				return zero, err
			}
			defer stage.Close()
			return wire.ReceiveCatalogStaged(source, q, stage)
		}
		r, err := wire.ReceiveCatalog(source, q)
		if err != nil {
			return zero, err
		}
		return r, nil
	}
	r, err := read()
	diagnostic := err == wire.ErrLogDenied || err == wire.ErrLogIntegrity || err == wire.ErrLogLimit
	if err != nil {
		if !diagnostic {
			cancel()
		}
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if e := idle.Finish(); errors.Is(e, wire.ErrInactivity) {
		return zero, e
	}
	if diagnostic {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(waitErr, &exit) || exit.ExitCode() != 5 {
			return zero, wire.ErrProtocol
		}
	}
	if err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if waitErr != nil {
		return zero, waitErr
	}
	return r, nil
}
