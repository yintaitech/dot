package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/e4metrics"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

var ErrBindingMismatch = errors.New("REQUEST_BINDING_MISMATCH")
var ErrUnknown = errors.New("UNKNOWN")

// Outcome is internal verified terminal data, not a wire receipt or an
// authorization token. The transport must re-admit each frame and END.
type Outcome struct {
	Status, Reason string
	Digest         *binding.Digest
	BaseSequence   *uint64
	Accepted       *Pin
	Transaction    *history.UUID
	Owner, Request history.UUID
}

// lookupTerminal validates a recorded terminal's shape and exact accepted
// association before disclosure. Mismatch checks must precede disclosure.
func lookupTerminal(ctx context.Context, tx pgx.Tx, s history.Scope, owner, request history.UUID) (Outcome, bool, error) {
	var out Outcome
	var status int16
	var digest []byte
	var base, seq pgtype.Int8
	var actor pgtype.UUID
	var ownerExists, actorExists bool
	e := tx.QueryRow(ctx, `SELECT q.outcome,q.reason,q.input_digest,q.base_seq,q.accepted_seq,q.decided_by,
 EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=q.owner_principal_id),
 EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=q.decided_by)
 FROM dot.request_results q WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4`,
		append(scopeArgs(s), sqlID(owner), sqlID(request))...).Scan(&status, &out.Reason, &digest, &base, &seq, &actor, &ownerExists, &actorExists)
	if errors.Is(e, pgx.ErrNoRows) {
		return Outcome{}, false, nil
	}
	if e != nil {
		return Outcome{}, false, e
	}
	if !ownerExists || !actorExists || !actor.Valid {
		return Outcome{}, false, corrupt("terminal principal")
	}
	out.Owner, out.Request = owner, request
	if digest != nil {
		d, e := sha(digest)
		if e != nil {
			return Outcome{}, false, e
		}
		out.Digest = &d
	}
	if base.Valid {
		if base.Int64 < 0 || base.Int64 > history.MaxRevisions {
			return Outcome{}, false, corrupt("terminal base")
		}
		b := uint64(base.Int64)
		out.BaseSequence = &b
	}
	switch status {
	case 1:
		if out.Digest == nil || !base.Valid || !seq.Valid || seq.Int64 <= 0 || seq.Int64-1 != base.Int64 || uuid(actor) != owner || out.Reason != "ACCEPTED" {
			return Outcome{}, false, corrupt("accepted terminal shape")
		}
		out.Status = "ACCEPTED"
		out.Accepted = &Pin{Sequence: uint64(seq.Int64)}
	case 2:
		if seq.Valid || out.Digest == nil && (base.Valid || out.Reason != "RESOLVED") || out.Digest != nil && (out.Reason == "RESOLVED" || uuid(actor) != owner) {
			return Outcome{}, false, corrupt("rejected terminal shape")
		}
		if out.Digest != nil {
			switch out.Reason {
			case "NO_CHANGES", "METADATA_ONLY":
				if !base.Valid {
					return Outcome{}, false, corrupt("missing no-op base")
				}
			case "CONFLICT":
			default:
				return Outcome{}, false, corrupt("unknown bound terminal reason")
			}
		}
		out.Status = "NOT_ACCEPTED"
	default:
		return Outcome{}, false, corrupt("terminal outcome")
	}
	if base.Valid {
		var exists bool
		if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=$3)", append(scopeArgs(s), base.Int64)...).Scan(&exists); e != nil {
			return Outcome{}, false, e
		}
		if !exists {
			return Outcome{}, false, corrupt("missing terminal base")
		}
	}
	var rid, tid pgtype.UUID
	var linkedSeq int64
	e = tx.QueryRow(ctx, "SELECT revision_id,transaction_id,seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", append(scopeArgs(s), sqlID(owner), sqlID(request))...).Scan(&rid, &tid, &linkedSeq)
	if out.Status == "ACCEPTED" {
		if errors.Is(e, pgx.ErrNoRows) {
			return Outcome{}, false, corrupt("missing linked revision")
		}
		if e != nil {
			return Outcome{}, false, e
		}
		if !rid.Valid || !tid.Valid || linkedSeq != int64(out.Accepted.Sequence) {
			return Outcome{}, false, corrupt("linked revision identity")
		}
		out.Accepted.ID = uuid(rid)
		id := uuid(tid)
		out.Transaction = &id
	} else {
		if e == nil {
			return Outcome{}, false, corrupt("rejected terminal linked to revision")
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return Outcome{}, false, e
		}
	}
	return out, true, nil
}
func verifyAccepted(ctx context.Context, tx pgx.Tx, s history.Scope, out Outcome) (Outcome, error) {
	if out.Status != "ACCEPTED" {
		return out, nil
	}
	seq := out.Accepted.Sequence
	if seq > history.MaxRevisions {
		return Outcome{}, corrupt("accepted sequence limit")
	}
	revs, e := revisions(ctx, tx, s, seq, seq)
	if e != nil {
		return Outcome{}, e
	}
	r := revs[0]
	if r.ID != out.Accepted.ID || out.Transaction == nil || r.Transaction == nil || r.Transaction.ID != *out.Transaction || r.Transaction.Owner != out.Owner || r.Transaction.Request != out.Request || r.Transaction.Input != *out.Digest || r.Transaction.Base != *out.BaseSequence {
		return Outcome{}, corrupt("terminal association")
	}
	pin := Pin{r.ID, seq}
	if _, _, e = load(ctx, tx, s, pin, nil); e != nil {
		return Outcome{}, e
	}
	out.Accepted = &pin
	id := r.Transaction.ID
	out.Transaction = &id
	return out, nil
}

// preparePayloads verifies bounded supplied bytes before acquiring write
// locks. An omitted digest is a scoped reuse request, not a global lookup.
// A supplied empty file must be a nonnil, zero-length slice.
func preparePayloads(in Input, payloads map[binding.Digest][]byte) (map[binding.Digest][]byte, error) {
	wanted := map[binding.Digest]history.Content{}
	for _, x := range in.Changes {
		if x.New != nil {
			if prior, ok := wanted[x.New.Digest]; ok && prior != *x.New {
				return nil, ErrInvalidInput
			}
			wanted[x.New.Digest] = *x.New
		}
	}
	if len(payloads) > len(wanted) {
		return nil, ErrInvalidInput
	}
	out := make(map[binding.Digest][]byte, len(payloads))
	var total uint64
	for d, b := range payloads {
		c, ok := wanted[d]
		if !ok || b == nil {
			return nil, ErrInvalidInput
		}
		total += uint64(len(b))
		if total > history.MaxChangeBytes {
			return nil, history.ErrLimit
		}
		if history.CheckContent(c, b) != nil {
			return nil, ErrInvalidInput
		}
		out[d] = bytes.Clone(b)
	}
	return out, nil
}
func verifyRules(ctx context.Context, tx pgx.Tx, in Input, payloads map[binding.Digest][]byte) error {
	var oldBytes, newBytes []byte
	var e error
	if in.OldRule != nil {
		oldBytes, e = readBytes(ctx, tx, in.Scope, *in.OldRule)
		if e != nil {
			return e
		}
		if _, e = parseIgnore(oldBytes); e != nil {
			return corrupt("invalid baseline ignore rules")
		}
	}
	if in.NewRule != nil {
		if b, ok := payloads[in.NewRule.Digest]; ok {
			newBytes = b
		} else {
			newBytes, e = readBytes(ctx, tx, in.Scope, *in.NewRule)
			if e != nil {
				return e
			}
		}
		rules, e := parseIgnore(newBytes)
		if e != nil {
			return e
		}
		for _, x := range in.Changes {
			if x.Operation == 1 && rules.excludes(x.Path) {
				return ErrInvalidInput
			}
		}
	}
	return nil
}

// persistRejection is the single write path for new NOT_ACCEPTED terminals.
// An INSERT with no SQL error is not proof of a durable barrier: a trigger
// can suppress or substitute the row. Check cardinality and independently
// read the exact stored association before the enclosing transaction commits.
func persistRejection(ctx context.Context, tx pgx.Tx, s history.Scope, owner, request, actor history.UUID, reason string, digest *binding.Digest, base *uint64) (Outcome, error) {
	var d []byte
	var b any
	if digest != nil {
		d = digest[:]
	}
	if base != nil {
		b = int64(*base)
	}
	args := append(scopeArgs(s), sqlID(owner), sqlID(request), reason, d, b, sqlID(actor))
	tag, e := tx.Exec(ctx, `INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,decided_by)
 VALUES($1,$2,$3,$4,2,$5,$6,$7,$8)`, args...)
	if e != nil {
		return Outcome{}, e
	}
	if tag.RowsAffected() != 1 {
		return Outcome{}, corrupt("rejected terminal insert cardinality")
	}
	if _, e = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); e != nil {
		return Outcome{}, e
	}
	// Exact scope/key, status, reason, nullability, binding, base, no
	// accepted revision, actual resolver and default transaction timestamp.
	// Never accept a substituted but otherwise structurally legal terminal.
	var matches bool
	e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.request_results
 WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4
 AND outcome=2 AND reason=$5 AND input_digest IS NOT DISTINCT FROM $6::bytea
 AND base_seq IS NOT DISTINCT FROM $7::bigint AND accepted_seq IS NULL
 AND decided_by=$8 AND decided_at=transaction_timestamp())`, args...).Scan(&matches)
	if e != nil {
		return Outcome{}, e
	}
	if !matches {
		return Outcome{}, corrupt("rejected terminal readback mismatch")
	}
	actual, found, e := lookupTerminal(ctx, tx, s, owner, request)
	if e != nil {
		return Outcome{}, e
	}
	if !found || actual.Status != "NOT_ACCEPTED" {
		return Outcome{}, corrupt("missing rejected terminal readback")
	}
	return actual, nil
}
func rejectBound(ctx context.Context, tx pgx.Tx, in Input, reason string, base *uint64) (Outcome, error) {
	return persistRejection(ctx, tx, in.Scope, in.Owner, in.Request, in.Owner, reason, &in.Digest, base)
}

// Commit accepts only independently decoded exact canonical input under the
// trusted actor, never an arbitrary prebuilt plan. One SQL transaction owns
// all accepted changes and terminal result. No automatic SQL retry.
func (a Authority) Commit(ctx context.Context, s history.Scope, descriptor, metadata []byte, claimed binding.Digest, payloads map[binding.Digest][]byte) (Outcome, error) {
	in, e := DecodeInput(descriptor, metadata, claimed, s, a.Actor)
	if e != nil {
		return Outcome{}, e
	}
	supplied, e := preparePayloads(in, payloads)
	if e != nil {
		return Outcome{}, e
	}
	var out Outcome
	e = a.locked(ctx, s, true, Operator, func(tx pgx.Tx, _ Role) error {
		var e error
		out, e = acceptLocked(ctx, tx, in, supplied)
		return e
	})
	// No returned terminal on SQL failure or ambiguous COMMIT acknowledgement.
	// In this component any nonclassified storage error is conservatively UNKNOWN.
	if e != nil {
		if errors.Is(e, ErrUnavailable) || errors.Is(e, ErrInvalidInput) || errors.Is(e, history.ErrLimit) || errors.Is(e, history.ErrIntegrity) || errors.Is(e, ErrBindingMismatch) {
			return Outcome{}, e
		}
		return Outcome{}, fmt.Errorf("%w: transaction acknowledgement unavailable", ErrUnknown)
	}
	// Check fresh result authorization after durable commit/replay. E3 must
	// again check each bounded wire admission and completion.
	if e = a.AdmitResult(ctx, s, in.Owner); e != nil {
		return Outcome{}, disclosureError(e)
	}
	return out, nil
}
func acceptLocked(ctx context.Context, tx pgx.Tx, in Input, payloads map[binding.Digest][]byte) (Outcome, error) {
	s := in.Scope
	existing, found, e := lookupTerminal(ctx, tx, s, in.Owner, in.Request)
	if e != nil {
		return Outcome{}, e
	}
	if found {
		if existing.Digest != nil && *existing.Digest != in.Digest {
			return Outcome{}, ErrBindingMismatch
		}
		return verifyAccepted(ctx, tx, s, existing)
	}
	p, e := head(ctx, tx, s)
	if e != nil {
		return Outcome{}, e
	}
	beforePrefix := e4metrics.Start("accept_prefix_validation")
	v, _, e := load(ctx, tx, s, p, nil)
	beforePrefix.Done()
	if e != nil {
		return Outcome{}, e
	}
	if p != in.Base {
		return rejectBound(ctx, tx, in, "CONFLICT", nil)
	}
	base, e := v.Snapshot(p.ID, p.Sequence)
	if e != nil {
		return Outcome{}, e
	}
	candidate, e := in.Candidate(base)
	if e != nil {
		return Outcome{}, e
	}
	if e = verifyRules(ctx, tx, in, payloads); e != nil {
		return Outcome{}, e
	}
	plan, e := history.PlanChanges(base, candidate, history.AllocateUUID)
	if e != nil {
		return Outcome{}, e
	}
	if len(plan.Records) != len(in.Changes) {
		return Outcome{}, ErrInvalidInput
	}
	if len(plan.Records) == 0 {
		reason := "NO_CHANGES"
		if in.Metadata != nil {
			reason = "METADATA_ONLY"
		}
		return rejectBound(ctx, tx, in, reason, &p.Sequence)
	}
	if p.Sequence >= history.MaxRevisions || v.TransitionCount()+uint64(len(plan.Records)) > history.MaxTransitions {
		return Outcome{}, history.ErrLimit
	}
	// Validate actual content bytes before use. Each unique new digest is
	// checked in this scope; inserted content is transactional.
	checked := map[binding.Digest]history.Content{}
	for _, rec := range plan.Records {
		if rec.Content != nil {
			c := *rec.Content
			if prior, ok := checked[c.Digest]; ok {
				if prior != c {
					return Outcome{}, ErrInvalidInput
				}
				continue
			}
			if e = ReuseContent(ctx, tx, s, c, payloads[c.Digest]); e != nil {
				return Outcome{}, e
			}
			checked[c.Digest] = c
		}
	}
	rid, e := history.AllocateUUID()
	if e != nil {
		return Outcome{}, e
	}
	tid, e := history.AllocateUUID()
	if e != nil {
		return Outcome{}, e
	}
	seq := p.Sequence + 1
	rev := history.Revision{ID: rid, Sequence: seq, Count: uint64(len(plan.Records)), Transaction: &history.Transaction{ID: tid, Owner: in.Owner, Request: in.Request, Base: p.Sequence, Input: in.Digest, Metadata: in.Metadata}}
	// Independently expected commitment from planned IDs and exact input,
	// computed BEFORE inserting any revision/result/version rows.
	rev.Digest, e = history.Commitment(s, rev, plan.Records)
	if e != nil {
		return Outcome{}, e
	}
	_, e = tx.Exec(ctx, `INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, append(scopeArgs(s), int64(seq), sqlID(rid), int64(p.Sequence), sqlID(tid), sqlID(in.Owner), sqlID(in.Request), in.Metadata, int64(rev.Count), rev.Digest[:])...)
	if e != nil {
		return Outcome{}, e
	}
	for _, rec := range plan.Records {
		if rec.Operation == 1 {
			if _, e = tx.Exec(ctx, "INSERT INTO dot.assets(repository_id,strand_id,asset_id,path,created_seq) VALUES($1,$2,$3,$4,$5)", append(scopeArgs(s), sqlID(rec.Asset), rec.Path, int64(seq))...); e != nil {
				return Outcome{}, e
			}
		}
		kind := int16(2)
		var d []byte
		if rec.Content != nil {
			kind = 1
			d = rec.Content.Digest[:]
		}
		if _, e = tx.Exec(ctx, "INSERT INTO dot.asset_versions(repository_id,strand_id,asset_id,seq,version_id,kind,digest) VALUES($1,$2,$3,$4,$5,$6,$7)", append(scopeArgs(s), sqlID(rec.Asset), int64(seq), sqlID(rec.Version), kind, d)...); e != nil {
			return Outcome{}, e
		}
	}
	if _, e = tx.Exec(ctx, `INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by)
 VALUES($1,$2,$3,$4,1,'ACCEPTED',$5,$6,$7,$3)`, append(scopeArgs(s), sqlID(in.Owner), sqlID(in.Request), in.Digest[:], int64(p.Sequence), int64(seq))...); e != nil {
		return Outcome{}, e
	}
	// Read actual persisted header/rows independently. Advancing head is
	// uncommitted and invisible; a failed readback rolls back every row.
	tag, e := tx.Exec(ctx, "UPDATE dot.strands SET head_seq=$3 WHERE repository_id=$1 AND strand_id=$2 AND head_seq=$4", append(scopeArgs(s), int64(seq), int64(p.Sequence))...)
	if e != nil {
		return Outcome{}, e
	}
	if tag.RowsAffected() != 1 {
		return Outcome{}, corrupt("head compare-and-set")
	}
	actual, e := revisions(ctx, tx, s, seq, seq)
	if e != nil {
		return Outcome{}, e
	}
	ar := actual[0]
	if ar.ID != rev.ID || ar.Count != rev.Count || ar.Digest != rev.Digest || ar.Transaction == nil || ar.Transaction.ID != tid || ar.Transaction.Owner != in.Owner || ar.Transaction.Request != in.Request || ar.Transaction.Input != in.Digest || ar.Transaction.Base != p.Sequence || !bytes.Equal(ar.Transaction.Metadata, in.Metadata) {
		return Outcome{}, corrupt("expected header/readback mismatch")
	}
	pin := Pin{rid, seq}
	afterPrefix := e4metrics.Start("accept_prefix_validation")
	rebuilt, _, e := load(ctx, tx, s, pin, nil)
	afterPrefix.Done()
	if e != nil {
		return Outcome{}, e
	}
	actualManifest, e := rebuilt.Snapshot(rid, seq)
	if e != nil {
		return Outcome{}, e
	}
	if !maps.Equal(actualManifest, plan.Manifest) {
		return Outcome{}, corrupt("expected manifest/readback mismatch")
	}
	if _, e = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); e != nil {
		return Outcome{}, e
	}
	return Outcome{Status: "ACCEPTED", Reason: "ACCEPTED", Digest: &in.Digest, BaseSequence: &p.Sequence, Accepted: &pin, Transaction: &tid, Owner: in.Owner, Request: in.Request}, nil
}
