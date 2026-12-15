// Package store contains internal E1 PostgreSQL primitives. The calling
// authority must perform scope authorization, pin admission and output
// admission in E2/E3; no exported external service or transport is provided.
package store

import (
	"context"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/e4metrics"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// Pin is a trusted internal scoped reference established by admission or
// exact resolution, not a caller-supplied sequence or a grant of access.
type Pin struct {
	ID       history.UUID
	Sequence uint64
}
type Reader struct{ Conn *pgx.Conn }

var ErrUnavailable = errors.New("DENIED_OR_UNAVAILABLE")

func corrupt(s string) error            { return fmt.Errorf("%w: %s", history.ErrIntegrity, s) }
func sqlID(id history.UUID) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte(id), Valid: true} }
func uuid(u pgtype.UUID) history.UUID   { return history.UUID(u.Bytes) }
func sha(b []byte) (binding.Digest, error) {
	var d binding.Digest
	if len(b) != len(d) {
		return d, corrupt("digest length")
	}
	copy(d[:], b)
	return d, nil
}
func scopeArgs(s history.Scope) []any { return []any{sqlID(s.Repository), sqlID(s.Strand)} }
func (r Reader) read(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, e := r.Conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Head is obtained inside the same read snapshot. E2 will pin the authorized
// identity under short scope locks before calling explicit-pin operations.
func head(ctx context.Context, tx pgx.Tx, s history.Scope) (Pin, error) {
	var seq int64
	var id, repo pgtype.UUID
	e := tx.QueryRow(ctx, `SELECT s.head_seq,r.revision_id,p.repository_id FROM dot.strands s
 LEFT JOIN dot.repositories p ON p.repository_id=s.repository_id
 LEFT JOIN dot.revisions r ON (r.repository_id,r.strand_id,r.seq)=(s.repository_id,s.strand_id,s.head_seq)
 WHERE s.repository_id=$1 AND s.strand_id=$2`, scopeArgs(s)...).Scan(&seq, &id, &repo)
	if errors.Is(e, pgx.ErrNoRows) {
		return Pin{}, ErrUnavailable
	}
	if e != nil {
		return Pin{}, e
	}
	if !repo.Valid || uuid(repo) != s.Repository {
		return Pin{}, corrupt("missing repository relation")
	}
	if seq < 0 || seq > history.MaxRevisions || !id.Valid {
		return Pin{}, corrupt("head")
	}
	return Pin{uuid(id), uint64(seq)}, nil
}

func revisions(ctx context.Context, tx pgx.Tx, s history.Scope, lo, hi uint64) ([]history.Revision, error) {
	defer e4metrics.Start("db_revisions").Done()
	args := append(scopeArgs(s), int64(lo), int64(hi))
	rows, e := tx.Query(ctx, `SELECT r.seq,r.revision_id,r.base_seq,r.transaction_id,r.owner_principal_id,r.request_id,CASE WHEN octet_length(r.metadata)<=36928 THEN r.metadata ELSE NULL END,octet_length(r.metadata),r.change_count,r.change_digest,
 q.outcome,q.base_seq,q.accepted_seq,q.input_digest,q.decided_by,q.reason,
 p.principal_id
 FROM dot.revisions r
 LEFT JOIN dot.request_results q ON (q.repository_id,q.strand_id,q.owner_principal_id,q.request_id)=(r.repository_id,r.strand_id,r.owner_principal_id,r.request_id)
 LEFT JOIN dot.principals p ON p.principal_id=r.owner_principal_id
 WHERE r.repository_id=$1 AND r.strand_id=$2 AND r.seq BETWEEN $3 AND $4 ORDER BY r.seq`, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]history.Revision, 0, hi-lo+1)
	for rows.Next() {
		e4metrics.Row("db_prefix", rows.RawValues())
		var seq, count int64
		var rid, tid, owner, req, actor, principal pgtype.UUID
		var base, qbase, qseq pgtype.Int8
		var metadataLength pgtype.Int4
		var outcome pgtype.Int2
		var reason pgtype.Text
		var metadata, commitment, input []byte
		if e = rows.Scan(&seq, &rid, &base, &tid, &owner, &req, &metadata, &metadataLength, &count, &commitment, &outcome, &qbase, &qseq, &input, &actor, &reason, &principal); e != nil {
			return nil, e
		}
		if metadataLength.Valid && (metadataLength.Int32 > 36928 || int(metadataLength.Int32) != len(metadata) || metadata == nil) {
			return nil, corrupt("metadata length")
		}
		if seq < 0 || count < 0 || count > history.MaxChanges || !rid.Valid {
			return nil, corrupt("revision shape")
		}
		d, e := sha(commitment)
		if e != nil {
			return nil, e
		}
		rev := history.Revision{ID: uuid(rid), Sequence: uint64(seq), Count: uint64(count), Digest: d}
		if seq == 0 {
			if base.Valid || tid.Valid || owner.Valid || req.Valid || metadata != nil || outcome.Valid || qbase.Valid || qseq.Valid || input != nil || actor.Valid || reason.Valid || principal.Valid {
				return nil, corrupt("genesis header")
			}
		} else {
			if !base.Valid || base.Int64 != seq-1 || !tid.Valid || !owner.Valid || !req.Valid || !principal.Valid || !outcome.Valid || outcome.Int16 != 1 || !qbase.Valid || qbase.Int64 != base.Int64 || !qseq.Valid || qseq.Int64 != seq || !actor.Valid || actor.Bytes != owner.Bytes || !reason.Valid || reason.String != "ACCEPTED" {
				return nil, corrupt("accepted result association")
			}
			if validateMetadata(metadata, true) != nil {
				return nil, corrupt("accepted metadata grammar")
			}
			bindingDigest, e := sha(input)
			if e != nil {
				return nil, e
			}
			rev.Transaction = &history.Transaction{ID: uuid(tid), Owner: uuid(owner), Request: uuid(req), Base: uint64(base.Int64), Input: bindingDigest, Metadata: metadata}
		}
		out = append(out, rev)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if uint64(len(out)) != hi-lo+1 {
		return nil, corrupt("missing revision")
	}
	return out, nil
}

func transitions(ctx context.Context, tx pgx.Tx, s history.Scope, lo, hi uint64) (map[uint64][]history.Transition, error) {
	defer e4metrics.Start("db_transitions").Done()
	args := append(scopeArgs(s), int64(lo), int64(hi))
	rows, e := tx.Query(ctx, `SELECT v.seq,v.asset_id,v.version_id,v.kind,v.digest,CASE WHEN octet_length(a.path)<=1024 THEN a.path ELSE NULL END,a.created_seq,c.digest,c.byte_length
 FROM dot.asset_versions v
 LEFT JOIN dot.assets a ON (a.repository_id,a.strand_id,a.asset_id)=(v.repository_id,v.strand_id,v.asset_id)
 LEFT JOIN dot.contents c ON (c.repository_id,c.strand_id,c.digest)=(v.repository_id,v.strand_id,v.digest)
 WHERE v.repository_id=$1 AND v.strand_id=$2 AND v.seq BETWEEN $3 AND $4 ORDER BY v.seq,v.asset_id`, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[uint64][]history.Transition{}
	for rows.Next() {
		e4metrics.Row("db_prefix", rows.RawValues())
		var seq int64
		var aid, vid pgtype.UUID
		var kind int16
		var d, joined []byte
		var path pgtype.Text
		var created, length pgtype.Int8
		if e = rows.Scan(&seq, &aid, &vid, &kind, &d, &path, &created, &joined, &length); e != nil {
			return nil, e
		}
		if seq < 0 || !aid.Valid || !vid.Valid || !path.Valid || !created.Valid || created.Int64 <= 0 {
			return nil, corrupt("missing asset relation")
		}
		x := history.Transition{Asset: uuid(aid), Version: uuid(vid), Path: path.String, Created: uint64(created.Int64)}
		switch kind {
		case 1:
			hash, e := sha(d)
			if e != nil {
				return nil, e
			}
			got, e := sha(joined)
			if e != nil || got != hash || !length.Valid || length.Int64 < 0 || length.Int64 > history.MaxAssetBytes {
				return nil, corrupt("missing or invalid content relation")
			}
			x.Content = &history.Content{Digest: hash, Length: uint64(length.Int64)}
		case 2:
			if d != nil || joined != nil || length.Valid {
				return nil, corrupt("tombstone content")
			}
		default:
			return nil, corrupt("version kind")
		}
		seqU := uint64(seq)
		if len(out[seqU]) >= history.MaxChanges {
			return nil, corrupt("transition count limit")
		}
		out[seqU] = append(out[seqU], x)
	}
	return out, rows.Err()
}

// checkHistoryTail is scoped to this Strand and uses the caller's snapshot.
// It is used at the current head and for pins beyond it, not for normal
// earlier pins: unrelated later commitments need not be inspected.
func checkHistoryTail(ctx context.Context, tx pgx.Tx, s history.Scope, seq uint64) error {
	var tail bool
	args := append(scopeArgs(s), int64(seq))
	e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq>$3) OR EXISTS(SELECT 1 FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2 AND seq>$3) OR EXISTS(SELECT 1 FROM dot.assets WHERE repository_id=$1 AND strand_id=$2 AND created_seq>$3) OR EXISTS(SELECT 1 FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND outcome=1 AND accepted_seq>$3)`, args...).Scan(&tail)
	if e != nil {
		return e
	}
	if tail {
		return corrupt("history beyond head")
	}
	return nil
}

// load validates through an explicit pin. An optional earlier pin is captured
// from that same validation pass; nothing is returned until the full requested
// prefix and both identities have been checked.
func load(ctx context.Context, tx pgx.Tx, s history.Scope, p Pin, earlier *Pin) (*history.Verifier, map[string]history.Entry, error) {
	defer e4metrics.Start("prefix_validation").Done()
	current, e := head(ctx, tx, s)
	if e != nil {
		return nil, nil, e
	}
	if p.Sequence > current.Sequence {
		// A retained suffix above head is corruption, not an absent reference.
		// If there is no such evidence, do not infer lost history from an
		// arbitrary unknown sequence; external continuity is a DD-04 concern.
		if e = checkHistoryTail(ctx, tx, s, current.Sequence); e != nil {
			return nil, nil, e
		}
		return nil, nil, ErrUnavailable
	}
	if earlier != nil && earlier.Sequence > p.Sequence {
		return nil, nil, corrupt("diff range")
	}
	v := history.NewVerifier(s)
	var before map[string]history.Entry
	// Bounded DB fetch groups; no full-history metadata/blob aggregation.
	for lo := uint64(0); lo <= p.Sequence; {
		hi := min(lo+31, p.Sequence)
		revs, e := revisions(ctx, tx, s, lo, hi)
		if e != nil {
			return nil, nil, e
		}
		tr, e := transitions(ctx, tx, s, lo, hi)
		if e != nil {
			return nil, nil, e
		}
		for _, rev := range revs {
			if e = v.Add(rev, tr[rev.Sequence]); e != nil {
				return nil, nil, e
			}
			if earlier != nil && rev.Sequence == earlier.Sequence {
				before, e = v.Snapshot(earlier.ID, earlier.Sequence)
				if e != nil {
					return nil, nil, e
				}
			}
		}
		lo = hi + 1
	}
	if _, e = v.Snapshot(p.ID, p.Sequence); e != nil {
		return nil, nil, e
	}
	// Detect extra asset creations and accepted-result rows not reached by
	// reconstruction, including orphan records that an inner join could hide.
	var assets, versions, accepted int64
	args := append(scopeArgs(s), int64(p.Sequence))
	e = tx.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2 AND created_seq<=$3),
 (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2 AND seq<=$3),
 (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND outcome=1 AND (accepted_seq<=$3 OR accepted_seq IS NULL))`, args...).Scan(&assets, &versions, &accepted)
	if e != nil {
		return nil, nil, e
	}
	if assets != int64(v.AssetCount()) || versions != int64(v.TransitionCount()) || accepted != int64(p.Sequence) {
		return nil, nil, corrupt("orphan asset/version/result")
	}
	if p.Sequence == current.Sequence {
		if e = checkHistoryTail(ctx, tx, s, current.Sequence); e != nil {
			return nil, nil, e
		}
	}
	return v, before, nil
}

// Snapshot returns manifest metadata only. File bytes must be checked
// separately inside the same verified snapshot before materialization.
func (r Reader) Snapshot(ctx context.Context, s history.Scope, p Pin) (map[string]history.Entry, error) {
	var out map[string]history.Entry
	e := r.read(ctx, func(tx pgx.Tx) error {
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		out, e = v.Snapshot(p.ID, p.Sequence)
		return e
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}

func (r Reader) Diff(ctx context.Context, s history.Scope, from, to Pin) ([]history.Change, error) {
	var out []history.Change
	e := r.read(ctx, func(tx pgx.Tx) error {
		low, high := from, to
		reverse := false
		if low.Sequence > high.Sequence {
			low, high = high, low
			reverse = true
		}
		v, before, e := load(ctx, tx, s, high, &low)
		if e != nil {
			return e
		}
		after, e := v.Snapshot(high.ID, high.Sequence)
		if e != nil {
			return e
		}
		if reverse {
			out = history.Diff(after, before)
		} else {
			out = history.Diff(before, after)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}

func readBytes(ctx context.Context, tx pgx.Tx, s history.Scope, c history.Content) ([]byte, error) {
	defer e4metrics.Start("db_content_read").Done()
	args := append(scopeArgs(s), c.Digest[:])
	var size int64
	var data []byte
	// Bound the actual returned value even if a privileged corruption bypassed
	// the length constraint; never allocate arbitrary bytea from damaged rows.
	e := tx.QueryRow(ctx, `SELECT byte_length, CASE WHEN octet_length(bytes)<=$4 THEN bytes ELSE NULL END
 FROM dot.contents WHERE repository_id=$1 AND strand_id=$2 AND digest=$3`, append(args, int64(history.MaxAssetBytes))...).Scan(&size, &data)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, corrupt("missing content")
	}
	if e != nil {
		return nil, e
	}
	e4metrics.Count("db_content_rows", 1)
	e4metrics.Count("db_content_value_bytes", uint64(len(data))+8)
	if data == nil || size < 0 || uint64(size) != c.Length {
		return nil, corrupt("content length")
	}
	if e = history.CheckContent(c, data); e != nil {
		return nil, e
	}
	return data, nil
}

// Exact version resolution without an independently known revision validates
// through the current head before declaring missing. Tombstones are explicit.
func (r Reader) ReadVersion(ctx context.Context, s history.Scope, id history.UUID) (history.Version, []byte, error) {
	var out history.Version
	var data []byte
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
		out, ok = v.Version(id)
		if !ok {
			return ErrUnavailable
		}
		if out.Content != nil {
			data, e = readBytes(ctx, tx, s, *out.Content)
		}
		return e
	})
	if e != nil {
		return history.Version{}, nil, e
	}
	return out, data, nil
}

// Verify checks the complete current history and every referenced historical
// content blob. Ordinary structural reads do not hash unused old bytes.
func (r Reader) Verify(ctx context.Context, s history.Scope) error {
	return r.read(ctx, func(tx pgx.Tx) error { return verifyScope(ctx, tx, s) })
}

func verifyScope(ctx context.Context, tx pgx.Tx, s history.Scope) error {
	p, e := head(ctx, tx, s)
	if e != nil {
		return e
	}
	v, _, e := load(ctx, tx, s, p, nil)
	if e != nil {
		return e
	}
	var revisionMax int64
	var allAssets, allVersions, allAccepted, allContents int64
	e = tx.QueryRow(ctx, `SELECT
 (SELECT max(seq) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND outcome=1),
 (SELECT count(*) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&revisionMax, &allAssets, &allVersions, &allAccepted, &allContents)
	if e != nil {
		return e
	}
	refs := v.Contents()
	if revisionMax != int64(p.Sequence) || allAssets != int64(v.AssetCount()) || allVersions != int64(v.TransitionCount()) || allAccepted != int64(p.Sequence) || allContents != int64(len(refs)) {
		return corrupt("head or orphan history")
	}
	for d, n := range refs {
		if _, e = readBytes(ctx, tx, s, history.Content{Digest: d, Length: n}); e != nil {
			return e
		}
	}
	return nil
}

// ReuseContent is a transaction-scoped E1 primitive, not an acceptance API.
// Caller must already have validated authority, frozen bytes and scope under
// E2 locks. It never writes any revision, result, asset or head.
func ReuseContent(ctx context.Context, tx pgx.Tx, s history.Scope, c history.Content, data []byte) error {
	if c.Length > history.MaxAssetBytes {
		return history.ErrLimit
	}
	if data != nil {
		if e := history.CheckContent(c, data); e != nil {
			return e
		}
	}
	args := append(scopeArgs(s), c.Digest[:], int64(c.Length), data)
	if data != nil {
		if _, e := tx.Exec(ctx, `INSERT INTO dot.contents(repository_id,strand_id,digest,byte_length,bytes) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, args...); e != nil {
			return e
		}
	}
	stored, e := readBytes(ctx, tx, s, c)
	if e != nil {
		return e
	}
	if data != nil && string(stored) != string(data) {
		return corrupt("content collision")
	}
	return nil
}
