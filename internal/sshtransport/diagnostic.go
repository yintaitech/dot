package sshtransport

import (
	"context"
	"errors"
	"io"
	"os/exec"

	"github.com/yintaitech/dot/internal/wire"
)

// A diagnostic is useful only after a verified frame, EOF, and the
// authority's incomplete exit. SSH disconnects and false success do not count.
func finishExchange(ctx context.Context, cancel context.CancelFunc, idle *wire.IdleGuard, cmd *exec.Cmd, in, out io.Closer, exchangeErr error) error {
	diagnostic := exchangeErr == wire.ErrRemoteDenied || exchangeErr == wire.ErrRemoteIntegrity || exchangeErr == wire.ErrCommitBindingMismatch
	if exchangeErr != nil {
		if !diagnostic {
			cancel()
		}
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if err := idle.Finish(); errors.Is(err, wire.ErrInactivity) {
		return err
	}
	if diagnostic {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(waitErr, &exit) || exit.ExitCode() != 5 {
			return wire.ErrProtocol
		}
	}
	if exchangeErr != nil {
		return exchangeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return waitErr
}
