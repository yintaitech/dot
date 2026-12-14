package store

import (
	"context"
	"io"

	"github.com/yintaitech/dot/internal/wire"
)

// ServeLogSession is the internal single-command handshake adapter. Only a
// trusted forced-command host adapter may supply identity and the private
// spool directory. It must close the actual transport after this returns.
func (a Authority) ServeLogSession(ctx context.Context, input io.Reader, output io.Writer, trusted wire.Identity, spoolDir string) error {
	if trusted.PrincipalID != wireUUID(a.Actor.Principal) || spoolDir == "" {
		return wire.ErrProtocol
	}
	if err := wire.ReadHello(input); err != nil {
		return err
	}
	if err := wire.WriteHelloAck(output, trusted); err != nil {
		return err
	}
	return a.ServeLog(ctx, input, output, trusted, spoolDir)
}
