package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// commitNeed is advisory. No transaction or grant lock spans network
// upload. Terminal lookup precedes content availability. All existing
// content is verified against this exact authorized Strand.
func (a Authority) commitNeed(ctx context.Context, in Input) ([]binding.Digest, error) {
	need := []binding.Digest{}
	err := a.locked(ctx, in.Scope, false, Operator, func(tx pgx.Tx, _ Role) error {
		out, found, err := lookupTerminal(ctx, tx, in.Scope, in.Owner, in.Request)
		if err != nil {
			return err
		}
		if found {
			if out.Digest != nil && *out.Digest != in.Digest {
				return ErrBindingMismatch
			}
			_, err := verifyAccepted(ctx, tx, in.Scope, out)
			return err
		}
		seen := map[binding.Digest]history.Content{}
		for _, c := range in.Changes {
			if c.New == nil {
				continue
			}
			d := c.New.Digest
			if old, ok := seen[d]; ok {
				if old != *c.New {
					return ErrInvalidInput
				}
				continue
			}
			seen[d] = *c.New
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.contents WHERE repository_id=$1 AND strand_id=$2 AND digest=$3)",
				append(scopeArgs(in.Scope), d[:])...).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				need = append(need, d)
				continue
			}
			if _, err := readBytes(ctx, tx, in.Scope, *c.New); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(need, func(a, b binding.Digest) int { return bytes.Compare(a[:], b[:]) })
	return need, nil
}

// ServeCommit admits the exact owner before reading input streams. A
// complete verified upload is required before entering the accepting SQL
// transaction. Store.Commit independently decodes and rechecks everything.
func (a Authority) ServeCommit(ctx context.Context, input io.Reader, output io.Writer, id wire.Identity, serving string, predecessors ...string) error {
	q, err := wire.ReadRecoveryRequest(input, id, serving, predecessors...)
	if err != nil || q.Operation != "commit" || q.Owner != id.PrincipalID || id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	owner, _ := history.ParseUUID(q.Owner)
	request, _ := history.ParseUUID(q.Request)
	scope := history.Scope{Repository: repo, Strand: strand}
	if err := a.AdmitResult(ctx, scope, owner); err != nil {
		return err
	}
	raw, err := wire.ReadCommitBytes(input, "input_digest", 32)
	if err != nil || len(raw) != 32 {
		return wire.ErrProtocol
	}
	var claimed binding.Digest
	copy(claimed[:], raw)
	descriptor, err := wire.ReadCommitBytes(input, "descriptor", wire.MaxCommitDescriptor)
	if err != nil {
		return err
	}
	metadata, err := wire.ReadCommitBytes(input, "metadata", wire.MaxCommitMetadata)
	if err != nil {
		return err
	}
	if len(metadata) == 0 {
		metadata = nil
	}
	in, err := DecodeInput(descriptor, metadata, claimed, scope, a.Actor)
	if err != nil || in.Request != request {
		return ErrInvalidInput
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.AdmitResult(ctx, scope, owner)
	})
	// Only an authenticated current Operator owner can receive this code;
	// use the same fresh per-frame admission as the protected need stream.
	fail := func(err error) error {
		if errors.Is(err, ErrBindingMismatch) {
			if e := wire.SendCommitBindingMismatch(sender.Send); e != nil {
				return e
			}
		}
		return err
	}
	need, err := a.commitNeed(ctx, in)
	if err != nil {
		return fail(err)
	}
	if err := wire.SendCommitNeed(sender.Send, need); err != nil {
		return err
	}
	wanted := map[binding.Digest]history.Content{}
	for _, c := range in.Changes {
		if c.New != nil {
			wanted[c.New.Digest] = *c.New
		}
	}
	payloads := map[binding.Digest][]byte{}
	var total uint64
	for _, d := range need {
		c, ok := wanted[d]
		if !ok || c.Length > history.MaxChangeBytes-total {
			return ErrInvalidInput
		}
		b, err := wire.ReadCommitBytes(input, "content", c.Length)
		if err != nil || history.CheckContent(c, b) != nil {
			return ErrInvalidInput
		}
		payloads[d] = append([]byte{}, b...)
		total += c.Length
	}
	if err := wire.RequireEOF(input); err != nil {
		return err
	}
	out, err := a.Commit(ctx, scope, descriptor, metadata, claimed, payloads)
	if err != nil {
		return fail(err)
	}
	return a.sendOutcome(ctx, output, q, serving, scope, owner, request, out)
}
