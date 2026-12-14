package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

// checkOwner is called only under fresh scope locks. Unknown principals
// cannot acquire a permanent barrier, and ownership is not a grant.
func checkOwner(ctx context.Context, tx pgx.Tx, a Authority, role Role, owner history.UUID) error {
	if owner != a.Actor.Principal && role != Admin {
		return ErrUnavailable
	}
	var exists bool
	if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1)", sqlID(owner)).Scan(&exists); e != nil {
		return e
	}
	if !exists {
		return ErrUnavailable
	}
	return nil
}
func validRequest(id history.UUID) bool { return id[6]>>4 == 4 && id[8]>>6 == 2 }

// Result first pins an immutable terminal (or verifies absence) under short
// admission locks. An accepted result is independently read and verified in
// a consistent snapshot without grant locks. Fresh authorization gates
// disclosure. No durable mutation occurs even on UNKNOWN.
func (a Authority) Result(ctx context.Context, s history.Scope, owner, request history.UUID) (Outcome, error) {
	if !validRequest(request) {
		return Outcome{}, ErrInvalidInput
	}
	var out Outcome
	var found bool
	e := a.locked(ctx, s, false, Write, func(tx pgx.Tx, role Role) error {
		if e := checkOwner(ctx, tx, a, role, owner); e != nil {
			return e
		}
		var e error
		out, found, e = lookupTerminal(ctx, tx, s, owner, request)
		if e != nil {
			return e
		}
		if !found {
			// Missing terminal must not hide an accepted revision referring to it.
			var linked bool
			if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4)", append(scopeArgs(s), sqlID(owner), sqlID(request))...).Scan(&linked); e != nil {
				return e
			}
			if linked {
				return corrupt("missing accepted result")
			}
			out = Outcome{Status: "UNKNOWN", Owner: owner, Request: request}
		}
		return nil
	})
	if e != nil {
		return Outcome{}, e
	}
	if found && out.Status == "ACCEPTED" {
		original := out
		e = (Reader{Conn: a.Conn}).read(ctx, func(tx pgx.Tx) error {
			actual, ok, e := lookupTerminal(ctx, tx, s, owner, request)
			if e != nil {
				return e
			}
			if !ok || actual.Status != "ACCEPTED" || *actual.Accepted != *original.Accepted || *actual.Digest != *original.Digest || *actual.BaseSequence != *original.BaseSequence || *actual.Transaction != *original.Transaction {
				return corrupt("terminal changed after pin")
			}
			out, e = verifyAccepted(ctx, tx, s, actual)
			return e
		})
		if e != nil {
			return Outcome{}, e
		}
	}
	if e = a.AdmitResult(ctx, s, owner); e != nil {
		return Outcome{}, disclosureError(e)
	}
	return out, nil
}

// Resolve serializes with commit on the same Strand. Only a genuinely absent
// key in a verified head prefix can acquire a permanent unbound barrier.
// No candidate or digest is fabricated and existing terminals never mutate.
func (a Authority) Resolve(ctx context.Context, s history.Scope, owner, request history.UUID) (Outcome, error) {
	if !validRequest(request) {
		return Outcome{}, ErrInvalidInput
	}
	var out Outcome
	e := a.locked(ctx, s, true, Write, func(tx pgx.Tx, role Role) error {
		if e := checkOwner(ctx, tx, a, role, owner); e != nil {
			return e
		}
		existing, found, e := lookupTerminal(ctx, tx, s, owner, request)
		if e != nil {
			return e
		}
		if found {
			out, e = verifyAccepted(ctx, tx, s, existing)
			return e
		}
		p, e := head(ctx, tx, s)
		if e != nil {
			return e
		}
		if _, _, e = load(ctx, tx, s, p, nil); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,decided_by) VALUES($1,$2,$3,$4,2,'RESOLVED',$5)`, append(scopeArgs(s), sqlID(owner), sqlID(request), sqlID(a.Actor.Principal))...); e != nil {
			return e
		}
		out = Outcome{Status: "NOT_ACCEPTED", Reason: "RESOLVED", Owner: owner, Request: request}
		return nil
	})
	if e != nil {
		if errors.Is(e, ErrUnavailable) || errors.Is(e, ErrInvalidInput) || errors.Is(e, history.ErrIntegrity) {
			return Outcome{}, e
		}
		return Outcome{}, fmt.Errorf("%w: resolve acknowledgement unavailable", ErrUnknown)
	}
	if e = a.AdmitResult(ctx, s, owner); e != nil {
		return Outcome{}, disclosureError(e)
	}
	return out, nil
}

// A failed post-commit admission cannot undo durable history. Only denial
// or integrity is classified; transport/SQL failure is UNKNOWN to caller.
func disclosureError(e error) error {
	if errors.Is(e, ErrUnavailable) || errors.Is(e, history.ErrIntegrity) {
		return e
	}
	return fmt.Errorf("%w: result disclosure unavailable", ErrUnknown)
}
