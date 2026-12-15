package store

import (
	"context"
	"encoding/hex"
	"io"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// ServeRecovery validates original authority before any lookup or barrier.
// Base revision identity is looked up from verified durable history, never
// echoed from a caller's claimed base. END has fresh owner/role admission.
func (a Authority) ServeRecovery(ctx context.Context, input io.Reader, output io.Writer, id wire.Identity, serving string, predecessors ...string) (retErr error) {
	if id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	q, err := wire.ReadRecoveryRequest(input, id, serving, predecessors...)
	if err != nil || q.Operation == "commit" {
		return wire.ErrProtocol
	}
	if err := wire.RequireEOF(input); err != nil {
		return err
	}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	owner, _ := history.ParseUUID(q.Owner)
	request, _ := history.ParseUUID(q.Request)
	scope := history.Scope{Repository: repo, Strand: strand}
	g := &responseGuard{w: output}
	defer func() {
		retErr = g.diagnose(ctx, q.Operation, retErr, func(ctx context.Context) error { return a.AdmitResult(ctx, scope, owner) })
	}()
	var out Outcome
	if q.Operation == "result" {
		out, err = a.Result(ctx, scope, owner, request)
	} else {
		out, err = a.Resolve(ctx, scope, owner, request)
	}
	if err != nil {
		return err
	}
	return a.sendOutcome(ctx, g, q, serving, scope, owner, request, out)
}

func (a Authority) sendOutcome(ctx context.Context, output io.Writer, q wire.RecoveryRequest, serving string, scope history.Scope, owner, request history.UUID, out Outcome) error {
	var err error
	if out.Owner != owner || out.Request != request {
		return history.ErrIntegrity
	}
	e := wire.RecoveryEnd{RecoveryRequest: q, Serving: serving, Status: out.Status, Reason: out.Reason}
	if e.Status == "UNKNOWN" {
		e.Reason = "UNKNOWN"
	}
	if out.Digest != nil {
		v := hex.EncodeToString(out.Digest[:])
		e.Input = &v
	}
	if out.BaseSequence != nil {
		err = a.locked(ctx, scope, false, Operator, func(tx pgx.Tx, role Role) error {
			if err := checkOwner(ctx, tx, a, role, owner); err != nil {
				return err
			}
			var base pgtype.UUID
			if err := tx.QueryRow(ctx, "SELECT revision_id FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=$3",
				append(scopeArgs(scope), int64(*out.BaseSequence))...).Scan(&base); err != nil {
				return err
			}
			if !base.Valid {
				return history.ErrIntegrity
			}
			id := wireUUID(uuid(base))
			seq := strconv.FormatUint(*out.BaseSequence, 10)
			e.Base, e.BaseSeq = &id, &seq
			return nil
		})
		if err != nil {
			return err
		}
	}
	if out.Accepted != nil && out.Transaction != nil {
		r, seq, t := wireUUID(out.Accepted.ID), strconv.FormatUint(out.Accepted.Sequence, 10), wireUUID(*out.Transaction)
		e.Revision, e.Sequence, e.Transaction = &r, &seq, &t
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.AdmitResult(ctx, scope, owner)
	})
	return wire.WriteRecoveryEnd(sender.Send, e)
}
