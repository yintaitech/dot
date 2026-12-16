package store

import (
	"context"
	"encoding/hex"
	"errors"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// AddStrand persists both positive and definitive negative outcomes under
// the same repository lock as creation. Retrying an exact key cannot create
// another Strand, even if the first reply was lost.
func (a Authority) AddStrand(ctx context.Context, q wire.AddRequest) (wire.AddReceipt, error) {
	z := wire.AddReceipt{}
	repo, e := history.ParseUUID(q.Repository)
	if e != nil {
		return z, ErrInvalidInput
	}
	sid, e := history.ParseUUID(q.Strand)
	if e != nil {
		return z, ErrInvalidInput
	}
	request, e := history.ParseUUID(q.Request)
	if e != nil || q.Owner != wireUUID(a.Actor.Principal) || !history.ValidStrandName(q.Name) {
		return z, ErrInvalidInput
	}
	scope := history.Scope{Repository: repo, Strand: sid}
	hash, e := hex.DecodeString(q.Digest())
	if e != nil {
		return z, e
	}
	tx, e := beginAuthority(ctx, a.Conn)
	if e != nil {
		return z, e
	}
	defer tx.Rollback(ctx)
	if e = lockRepository(ctx, tx, repo, true); e != nil {
		return z, e
	}
	if e = requireRepositoryRole(ctx, tx, repo, a.Actor, Operator); e != nil {
		return z, e
	}
	r := wire.AddReceipt{Query: q, Digest: q.Digest()}
	var stored []byte
	var original, name string
	var proposed, genesis pgtype.UUID
	var reason pgtype.Text
	e = tx.QueryRow(ctx, `SELECT request_digest,original_authority_binding,proposed_strand_id,name,outcome,genesis_revision_id,rejected_reason
 FROM dot.strand_creation_receipt WHERE repository_id=$1 AND owner_principal_id=$2 AND request_id=$3`,
		sqlID(repo), sqlID(a.Actor.Principal), sqlID(request)).Scan(&stored, &original, &proposed, &name, &r.Outcome, &genesis, &reason)
	if e == nil {
		if hex.EncodeToString(stored) != r.Digest || original != q.Original || !proposed.Valid || uuid(proposed) != sid || name != q.Name {
			return z, ErrBindingMismatch
		}
		if genesis.Valid {
			r.Genesis = wireUUID(uuid(genesis))
		}
		if reason.Valid {
			r.Reason = reason.String
		}
		if !r.Valid(q) {
			return z, history.ErrIntegrity
		}
		if r.Outcome == "CREATED" {
			if e = tx.QueryRow(ctx, "SELECT name FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&name); e != nil || name != q.Name {
				return z, history.ErrIntegrity
			}
			if _, _, e = load(ctx, tx, scope, Pin{uuid(genesis), 0}, nil); e != nil {
				return z, e
			}
		}
		if e = tx.Commit(ctx); e != nil {
			return z, e
		}
		return r, nil
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return z, e
	}
	var nameExists, idExists bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.strands WHERE repository_id=$1 AND name COLLATE "C"=$3),EXISTS(SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2)`, sqlID(repo), sqlID(sid), q.Name).Scan(&nameExists, &idExists); e != nil {
		return z, e
	}
	var genesisID any
	var reasonValue any
	if nameExists {
		r.Outcome, r.Reason = "REJECTED", "NAME_CONFLICT"
	} else if idExists {
		r.Outcome, r.Reason = "REJECTED", "STRAND_ID_CONFLICT"
	} else {
		rid, e := history.AllocateUUID()
		if e != nil {
			return z, e
		}
		digest, e := history.Commitment(scope, history.Revision{ID: rid}, nil)
		if e != nil {
			return z, e
		}
		sp, e := tx.Begin(ctx)
		if e != nil {
			return z, e
		}
		_, e = sp.Exec(ctx, "INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES($1,$2,$3,0)", sqlID(repo), sqlID(sid), q.Name)
		if e != nil {
			sp.Rollback(ctx)
			var pe *pgconn.PgError
			if !errors.As(e, &pe) || pe.Code != "23505" {
				return z, e
			}
			switch pe.ConstraintName {
			case "strand_scoped_name":
				r.Reason = "NAME_CONFLICT"
			case "strands_pkey":
				r.Reason = "STRAND_ID_CONFLICT"
			default:
				return z, e
			}
			r.Outcome = "REJECTED"
		} else {
			if _, e = sp.Exec(ctx, "INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES($1,$2,0,$3,0,$4)", sqlID(repo), sqlID(sid), sqlID(rid), digest[:]); e != nil {
				sp.Rollback(ctx)
				return z, e
			}
			if e = sp.Commit(ctx); e != nil {
				return z, e
			}
			if _, _, e = load(ctx, tx, scope, Pin{rid, 0}, nil); e != nil {
				return z, e
			}
			genesisID = sqlID(rid)
			r.Outcome, r.Genesis = "CREATED", wireUUID(rid)
		}
	}
	if r.Reason != "" {
		reasonValue = r.Reason
	}
	if !r.Valid(q) {
		return z, history.ErrIntegrity
	}
	args := []any{sqlID(repo), sqlID(a.Actor.Principal), sqlID(request), hash, q.Original, sqlID(sid), q.Name, r.Outcome, genesisID, reasonValue}
	tag, e := tx.Exec(ctx, `INSERT INTO dot.strand_creation_receipt(repository_id,owner_principal_id,request_id,request_digest,original_authority_binding,proposed_strand_id,name,outcome,genesis_revision_id,rejected_reason) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, args...)
	if e != nil {
		return z, e
	}
	if tag.RowsAffected() != 1 {
		return z, corrupt("Add terminal insert cardinality")
	}
	if _, e = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); e != nil {
		return z, e
	}
	// No success or definitive rejection without the exact independently
	// read back barrier, including nullable Genesis and rejection reason.
	var matches bool
	e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.strand_creation_receipt
      WHERE repository_id=$1 AND owner_principal_id=$2 AND request_id=$3
      AND request_digest=$4 AND original_authority_binding=$5
      AND proposed_strand_id=$6 AND name=$7 AND outcome=$8
      AND genesis_revision_id IS NOT DISTINCT FROM $9::uuid
      AND rejected_reason IS NOT DISTINCT FROM $10::text)`, args...).Scan(&matches)
	if e != nil {
		return z, e
	}
	if !matches {
		return z, corrupt("Add terminal readback mismatch")
	}

	if e = tx.Commit(ctx); e != nil {
		return z, e
	}
	return r, nil
}
func (a Authority) admitRepository(ctx context.Context, repo history.UUID) error {
	tx, e := beginAuthority(ctx, a.Conn)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = lockRepository(ctx, tx, repo, false); e != nil {
		return e
	}
	if e = requireRepositoryRole(ctx, tx, repo, a.Actor, Operator); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (a Authority) ServeAdd(ctx context.Context, in io.Reader, out io.Writer, id wire.Identity, serving string, predecessors ...string) error {
	q, e := wire.ReadAddRequest(in, id, serving, predecessors...)
	if e != nil || wire.RequireEOF(in) != nil || id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	repo, _ := history.ParseUUID(q.Repository)
	g := &responseGuard{w: out}
	admit := func(ctx context.Context) error { return a.admitRepository(ctx, repo) }
	r, e := a.AddStrand(ctx, q)
	if e != nil {
		// An error is never a definitive creation rejection. On replay the
		// caller retains its original intent.
		if errors.Is(e, ErrBindingMismatch) {
			if er := admit(ctx); er != nil {
				return g.diagnose(ctx, q.Operation, er, admit)
			}
			if er := wire.WriteDiagnostic(g, q.Operation, wire.ErrCommitBindingMismatch); er != nil {
				return er
			}
			return e
		}
		return g.diagnose(ctx, q.Operation, e, admit)
	}
	sender := wire.NewProtectedSender(ctx, g, admit)
	return g.diagnose(ctx, q.Operation, wire.SendAddReceipt(sender.Send, q, r), admit)
}
