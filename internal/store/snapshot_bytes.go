package store

import (
	"context"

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
