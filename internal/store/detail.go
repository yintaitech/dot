package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
)

type RevisionDetail struct {
	Revision history.Revision
	Manifest map[string]history.Entry
}
type TransactionDetail struct {
	Revision history.Revision
	Versions []history.Version
}
type LogEntry struct {
	RevisionID, TransactionID, BaseRevisionID, Owner, Request history.UUID
	Sequence, BaseSequence                                    uint64
}
type LogResult struct {
	Pin      Pin
	Entries  []LogEntry
	Messages []string
}

// All exact selectors are internal; caller owns admission/authorization.
// Pin-aware reads never consult a later head as a replacement for the pin.
func (r Reader) ReadRevision(ctx context.Context, s history.Scope, p Pin) (RevisionDetail, error) {
	var out RevisionDetail
	e := r.read(ctx, func(tx pgx.Tx) error {
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		out.Manifest, e = v.Snapshot(p.ID, p.Sequence)
		if e != nil {
			return e
		}
		revs, e := revisions(ctx, tx, s, p.Sequence, p.Sequence)
		if e != nil {
			return e
		}
		out.Revision = revs[0]
		return nil
	})
	if e != nil {
		return RevisionDetail{}, e
	}
	return out, nil
}
func (r Reader) ReadPath(ctx context.Context, s history.Scope, p Pin, path string) (history.Entry, []byte, error) {
	var out history.Entry
	var data []byte
	if e := history.ValidatePath(path); e != nil {
		return out, nil, e
	}
	e := r.read(ctx, func(tx pgx.Tx) error {
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		m, e := v.Snapshot(p.ID, p.Sequence)
		if e != nil {
			return e
		}
		var ok bool
		out, ok = m[path]
		if !ok {
			return ErrUnavailable
		}
		data, e = readBytes(ctx, tx, s, out.Content)
		return e
	})
	if e != nil {
		return history.Entry{}, nil, e
	}
	return out, data, nil
}

// ResolveRevision locates a scoped explicit Revision ID and verifies its
// required prefix in the same repeatable-read snapshot. For a missing ID,
// validate through current head before concluding absence.
func (r Reader) ResolveRevision(ctx context.Context, s history.Scope, id history.UUID) (Pin, error) {
	var out Pin
	e := r.read(ctx, func(tx pgx.Tx) error {
		current, e := head(ctx, tx, s)
		if e != nil {
			return e
		}
		var seq int64
		e = tx.QueryRow(ctx, `SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND revision_id=$3`, append(scopeArgs(s), sqlID(id))...).Scan(&seq)
		if errors.Is(e, pgx.ErrNoRows) {
			if _, _, e = load(ctx, tx, s, current, nil); e != nil {
				return e
			}
			return ErrUnavailable
		}
		if e != nil {
			return e
		}
		if seq < 0 {
			return corrupt("revision sequence")
		}
		target := Pin{id, uint64(seq)}
		if _, _, e = load(ctx, tx, s, target, nil); e != nil {
			return e
		}
		out = target
		return nil
	})
	if e != nil {
		return Pin{}, e
	}
	return out, nil
}
func (r Reader) ReadAsset(ctx context.Context, s history.Scope, id history.UUID) ([]history.Version, error) {
	var out []history.Version
	e := r.read(ctx, func(tx pgx.Tx) error {
		p, e := head(ctx, tx, s)
		if e != nil {
			return e
		}
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		var ok bool
		out, ok = v.AssetVersions(id)
		if !ok {
			return ErrUnavailable
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}
func (r Reader) ReadTransaction(ctx context.Context, s history.Scope, id history.UUID) (TransactionDetail, error) {
	var out TransactionDetail
	e := r.read(ctx, func(tx pgx.Tx) error {
		p, e := head(ctx, tx, s)
		if e != nil {
			return e
		}
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		var seq int64
		e = tx.QueryRow(ctx, `SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND transaction_id=$3 AND seq<=$4`, append(scopeArgs(s), sqlID(id), int64(p.Sequence))...).Scan(&seq)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrUnavailable
		}
		if e != nil {
			return e
		}
		if seq <= 0 {
			return corrupt("transaction sequence")
		}
		revs, e := revisions(ctx, tx, s, uint64(seq), uint64(seq))
		if e != nil {
			return e
		}
		if revs[0].Transaction == nil || revs[0].Transaction.ID != id {
			return corrupt("transaction identity")
		}
		out = TransactionDetail{Revision: revs[0], Versions: v.RevisionVersions(uint64(seq))}
		if uint64(len(out.Versions)) != out.Revision.Count {
			return corrupt("transaction versions")
		}
		return nil
	})
	if e != nil {
		return TransactionDetail{}, e
	}
	return out, nil
}
func (r Reader) DiffVersions(ctx context.Context, s history.Scope, from, to history.UUID) (history.VersionComparison, error) {
	var out history.VersionComparison
	e := r.read(ctx, func(tx pgx.Tx) error {
		p, e := head(ctx, tx, s)
		if e != nil {
			return e
		}
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		b, bok := v.Version(from)
		a, aok := v.Version(to)
		if !bok || !aok {
			return ErrUnavailable
		}
		out = history.CompareVersions(b, a)
		return nil
	})
	if e != nil {
		return history.VersionComparison{}, e
	}
	return out, nil
}

// Log returns only compact identities, not arbitrary user metadata.
// nil limit means the complete prefix; caller validates CLI syntax separately.
func (r Reader) Log(ctx context.Context, s history.Scope, p Pin, limit *uint64, includeMessage ...bool) (LogResult, error) {
	var out LogResult
	if len(includeMessage) > 1 {
		return out, ErrInvalidInput
	}
	messages := len(includeMessage) == 1 && includeMessage[0]
	if limit != nil && (*limit == 0 || *limit > history.MaxRevisions) {
		return out, history.ErrLimit
	}
	e := r.read(ctx, func(tx pgx.Tx) error {
		if _, _, e := load(ctx, tx, s, p, nil); e != nil {
			return e
		}
		n := p.Sequence
		if limit != nil && *limit < n {
			n = *limit
		}
		out = LogResult{Pin: p, Entries: make([]LogEntry, 0, n)}
		args := append(scopeArgs(s), int64(p.Sequence), int64(n))
		rows, e := tx.Query(ctx, `SELECT r.seq,r.revision_id,r.transaction_id,r.owner_principal_id,r.request_id,r.base_seq,b.revision_id
  FROM dot.revisions r JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(r.repository_id,r.strand_id,r.base_seq)
  WHERE r.repository_id=$1 AND r.strand_id=$2 AND r.seq>0 AND r.seq<=$3 ORDER BY r.seq DESC LIMIT $4`, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var seq, base int64
			var rid, tid, owner, req, bid pgtype.UUID
			if e = rows.Scan(&seq, &rid, &tid, &owner, &req, &base, &bid); e != nil {
				return e
			}
			if seq <= 0 || base != seq-1 || uint64(seq) != p.Sequence-uint64(len(out.Entries)) || !rid.Valid || !tid.Valid || !owner.Valid || !req.Valid || !bid.Valid {
				return corrupt("log identity")
			}
			out.Entries = append(out.Entries, LogEntry{RevisionID: uuid(rid), TransactionID: uuid(tid), BaseRevisionID: uuid(bid), Owner: uuid(owner), Request: uuid(req), Sequence: uint64(seq), BaseSequence: uint64(base)})
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if uint64(len(out.Entries)) != n {
			return corrupt("log count")
		}
		rows.Close()
		// Message projection is derived only from already validated
		// immutable revision headers in the same read snapshot. Bound
		// aggregate bytes before staging the human representation.
		if messages {
			out.Messages = make([]string, 0, n)
			var total uint64
			for i := uint64(0); i < n; {
				batch := min(uint64(128), n-i)
				hi := p.Sequence - i
				lo := hi - batch + 1
				revs, err := revisions(ctx, tx, s, lo, hi)
				if err != nil {
					return err
				}
				for j := len(revs) - 1; j >= 0; j-- {
					rv := revs[j]
					entry := out.Entries[len(out.Messages)]
					if rv.ID != entry.RevisionID || rv.Transaction == nil || rv.Transaction.ID != entry.TransactionID {
						return corrupt("log message association")
					}
					d := decoder{b: rv.Transaction.Metadata}
					d.tag("DOT-COMMIT-METADATA-V1")
					msg := d.field(4096)
					if d.err != nil || len(msg) == 0 {
						return corrupt("log message")
					}
					total += uint64(len(msg))
					if total > 512*1024*1024 {
						return history.ErrLimit
					}
					out.Messages = append(out.Messages, string(msg))
				}
				i += batch
			}
		}
		return nil
	})
	if e != nil {
		return LogResult{}, e
	}
	return out, nil
}
