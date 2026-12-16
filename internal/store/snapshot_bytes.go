package store

import (
	"context"
	"errors"
	"github.com/yintaitech/dot/internal/wire"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

type File struct {
	Entry history.Entry
	Bytes []byte
}

// ReadSnapshotBytes assembles a complete byte-verified snapshot in one
// read-only DB transaction. MaxLiveBytes bounds logical byte allocation.
// No caller sees a partially filled map on failure. External spooling and
// fresh authorization before transmission belong to E3.
func (r Reader) ReadSnapshotBytes(ctx context.Context, s history.Scope, p Pin) (map[string]File, error) {
	var out map[string]File
	e := r.read(ctx, func(tx pgx.Tx) error {
		v, _, e := load(ctx, tx, s, p, nil)
		if e != nil {
			return e
		}
		manifest, e := v.Snapshot(p.ID, p.Sequence)
		if e != nil {
			return e
		}
		out = make(map[string]File, len(manifest))
		var size uint64
		for path, entry := range manifest {
			size += entry.Content.Length
			if size > history.MaxLiveBytes {
				return history.ErrLimit
			}
			data, e := readBytes(ctx, tx, s, entry.Content)
			if e != nil {
				return e
			}
			out[path] = File{Entry: entry, Bytes: data}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}

// ReadContinuousSnapshotBytes verifies the current pinned head and expected
// prior exact revision in one read snapshot before building the target.
func (r Reader) ReadContinuousSnapshotBytes(ctx context.Context, s history.Scope, q wire.SnapshotRequest) (map[string]File, Pin, Pin, error) {
	var out map[string]File
	var target, checked Pin
	e := r.read(ctx, func(tx pgx.Tx) error {
		var e error
		checked, e = head(ctx, tx, s)
		if e != nil {
			return e
		}
		target = checked
		if q.RevisionID != "" {
			id, e := history.ParseUUID(q.RevisionID)
			if e != nil {
				return e
			}
			var seq int64
			e = tx.QueryRow(ctx, "SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND revision_id=$3", append(scopeArgs(s), sqlID(id))...).Scan(&seq)
			if errors.Is(e, pgx.ErrNoRows) {
				return ErrUnavailable
			}
			if e != nil {
				return e
			}
			if seq < 0 || uint64(seq) > checked.Sequence {
				return history.ErrIntegrity
			}
			target = Pin{id, uint64(seq)}
		}
		if q.Initialize && checked.Sequence != 0 {
			return ErrUnavailable
		}
		var earlier *Pin
		if target != checked {
			earlier = &target
		}
		v, manifest, e := load(ctx, tx, s, checked, earlier)
		if e != nil {
			return e
		}
		if q.KnownRevision != "" {
			id, e := history.ParseUUID(q.KnownRevision)
			if e != nil {
				return e
			}
			seq, e := strconv.ParseUint(q.KnownSequence, 10, 64)
			if e != nil {
				return history.ErrIntegrity
			}
			n, ok := v.RevisionSequence(id)
			if !ok || n != seq || seq > checked.Sequence {
				return history.ErrIntegrity
			}
		}
		if earlier == nil {
			manifest, e = v.Snapshot(checked.ID, checked.Sequence)
			if e != nil {
				return e
			}
		}
		if manifest == nil {
			return history.ErrIntegrity
		}
		out = make(map[string]File, len(manifest))
		var size uint64
		for path, entry := range manifest {
			size += entry.Content.Length
			if size > history.MaxLiveBytes {
				return history.ErrLimit
			}
			b, e := readBytes(ctx, tx, s, entry.Content)
			if e != nil {
				return e
			}
			out[path] = File{Entry: entry, Bytes: b}
		}
		return nil
	})
	if e != nil {
		return nil, Pin{}, Pin{}, e
	}
	return out, target, checked, nil
}
