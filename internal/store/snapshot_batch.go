package store

import (
	"context"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// ServeSnapshotBatch handles only independently pinned read operations.
// Each member has its own protected response boundary. Batch acknowledgement
// and final END also have separate boundaries; there is no lock over IO.
func (a Authority) ServeSnapshotBatch(ctx context.Context, input io.Reader, output io.Writer, id wire.Identity) error {
	if id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	b := &wire.BatchBudget{}
	input = b.Reader(input)
	output = b.Writer(output)
	h, e := wire.ReadBatchHeader(input, id)
	if e != nil {
		return e
	}
	repo, e := history.ParseUUID(h.Repository)
	if e != nil {
		return wire.ErrProtocol
	}
	var role Role
	auth := func(ctx context.Context) error {
		tx, e := beginAuthority(ctx, a.Conn)
		if e != nil {
			return e
		}
		defer tx.Rollback(ctx)
		if e = lockRepository(ctx, tx, repo, false); e != nil {
			return e
		}
		current, e := repositoryRole(ctx, tx, repo, a.Actor)
		if e != nil {
			return e
		}
		if current < Operator || role != NoRole && current != role {
			return ErrUnavailable
		}
		role = current
		return tx.Commit(ctx)
	}
	sendOuter := func(f wire.Frame) error {
		g := &responseGuard{w: output}
		e := wire.NewProtectedSender(ctx, g, auth).Send(f)
		return g.diagnose(ctx, h.Operation, e, auth)
	}
	if e = sendOuter(wire.BatchAccept(h)); e != nil {
		return e
	}
	for {
		m, finish, e := wire.ReadBatchNext(input)
		if e != nil {
			return e
		}
		if finish != nil {
			if b.Count == 0 || *finish != b.Finish(h, "batch_request_end") || wire.RequireEOF(input) != nil {
				return wire.ErrProtocol
			}
			return sendOuter(wire.BatchEnd(h, b))
		}
		if e = b.Admit(h, m); e != nil {
			return e
		}
		strand, e := history.ParseUUID(m.Request.StrandID)
		if e != nil {
			return wire.ErrProtocol
		}
		s := history.Scope{Repository: repo, Strand: strand}
		admit := func(ctx context.Context) error {
			return a.locked(ctx, s, false, Operator, func(_ pgx.Tx, r Role) error {
				if r != role {
					return ErrUnavailable
				}
				return nil
			})
		}
		// A diagnosis is terminal for the entire batch. No buffered member
		// becomes publishable. Preserve the standalone rule: after a frame
		// has been attempted in this member, close incomplete instead.
		g := &responseGuard{w: output}
		e = func() error {
			if e := admit(ctx); e != nil {
				return e
			}
			manifest, content, e := a.snapshotData(ctx, s, m.Request)
			if e != nil {
				return e
			}
			sender := wire.NewProtectedSender(ctx, g, admit)
			return wire.SendBatchSnapshot(sender.Send, input, m, manifest, content, b)
		}()
		if e != nil {
			return g.diagnose(ctx, m.Request.Operation(), e, admit)
		}
	}
}
