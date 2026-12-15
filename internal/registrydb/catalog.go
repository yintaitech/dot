package registrydb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

	"github.com/yintaitech/dot/internal/history"
)

// An observation remains present until exact sealed generation publication.
// The path/attempt/scope identity is durable before network receipt. The
// workspace layer binds the protected spool to this attempt and does not
// verify a complete catalogue before its durable completion seal exists.
var ErrRegression = errors.New("catalog regressed")

type Observation struct {
	Path                   string
	Attempt, Scope, Digest []byte
	Count                  sql.NullInt64
}

func (d *DB) Observation(ctx context.Context, path string) (Observation, error) {
	var o Observation
	e := d.QueryRow(ctx, "SELECT path,attempt,scope,source_digest,source_count FROM catalog_observation WHERE path=?", path).Scan(&o.Path, &o.Attempt, &o.Scope, &o.Digest, &o.Count)
	return o, e
}
func BeginObservation(ctx context.Context, tx *sql.Tx, o Observation) error {
	if !validPath(o.Path) || len(o.Attempt) != 16 || len(o.Scope) == 0 || o.Digest != nil || o.Count.Valid {
		return ErrUnsafe
	}
	_, e := tx.ExecContext(ctx, "INSERT INTO catalog_observation(path,attempt,scope) VALUES(?,?,?)", o.Path, o.Attempt, o.Scope)
	return e
}
func ReadObservation(ctx context.Context, tx *sql.Tx, path string) (Observation, error) {
	var o Observation
	e := tx.QueryRowContext(ctx, "SELECT path,attempt,scope,source_digest,source_count FROM catalog_observation WHERE path=?", path).Scan(&o.Path, &o.Attempt, &o.Scope, &o.Digest, &o.Count)
	return o, e
}
func VerifyObservation(ctx context.Context, tx *sql.Tx, o Observation) error {
	if len(o.Attempt) != 16 || len(o.Digest) != 32 || !o.Count.Valid || o.Count.Int64 < 0 || o.Count.Int64 > MaxCatalogMembers {
		return ErrUnsafe
	}
	existing, e := ReadObservation(ctx, tx, o.Path)
	if e != nil {
		return e
	}
	if !bytes.Equal(existing.Attempt, o.Attempt) || !bytes.Equal(existing.Scope, o.Scope) {
		return ErrUnsafe
	}
	if existing.Count.Valid {
		if existing.Count != o.Count || !bytes.Equal(existing.Digest, o.Digest) {
			return ErrUnsafe
		}
		return nil
	}
	r, e := tx.ExecContext(ctx, "UPDATE catalog_observation SET source_digest=?,source_count=? WHERE path=? AND attempt=? AND source_digest IS NULL", o.Digest, o.Count.Int64, o.Path, o.Attempt)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrUnsafe
	}
	return nil
}

type Member struct {
	Strand, Revision []byte
	Sequence         int64
	Name             string
}
type Generation struct {
	ID, Collection, Digest []byte
	Count                  int
	Sealed                 bool
}

func ReadGeneration(ctx context.Context, tx *sql.Tx, id []byte) (Generation, error) {
	var g Generation
	e := tx.QueryRowContext(ctx, "SELECT id,collection_id,digest,count,sealed FROM catalog_generation WHERE id=?", id).Scan(&g.ID, &g.Collection, &g.Digest, &g.Count, &g.Sealed)
	return g, e
}
func BeginGeneration(ctx context.Context, tx *sql.Tx, path string, g Generation) error {
	o, e := ReadObservation(ctx, tx, path)
	if e != nil {
		return e
	}
	if !o.Count.Valid || int(o.Count.Int64) != g.Count || !bytes.Equal(o.Digest, g.Digest) || !bytes.Equal(o.Attempt, g.ID) || g.Sealed {
		return ErrUnsafe
	}
	old, e := ReadGeneration(ctx, tx, g.ID)
	if e == nil {
		if old.Count != g.Count || !bytes.Equal(old.Collection, g.Collection) || !bytes.Equal(old.Digest, g.Digest) {
			return ErrUnsafe
		}
		return nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO catalog_generation(id,collection_id,digest,count,sealed) VALUES(?,?,?,?,0)", g.ID, g.Collection, g.Digest, g.Count)
	return e
}
func StageMembers(ctx context.Context, tx *sql.Tx, generation []byte, members []Member) error {
	if len(members) > 1000 {
		return ErrLimit
	}
	g, e := ReadGeneration(ctx, tx, generation)
	if e != nil {
		return e
	}
	if g.Sealed {
		return ErrUnsafe
	}
	stmt, e := tx.PrepareContext(ctx, "INSERT INTO catalog_member(generation,strand,revision,seq,name) VALUES(?,?,?,?,?) ON CONFLICT(generation,strand) DO NOTHING")
	if e != nil {
		return e
	}
	defer stmt.Close()
	added := int64(0)
	for _, m := range members {
		if len(m.Strand) != 16 || len(m.Revision) != 16 || m.Sequence < 0 || m.Sequence > 100000 || !history.ValidCatalogLabel(m.Name) {
			return ErrUnsafe
		}
		res, e := stmt.ExecContext(ctx, generation, m.Strand, m.Revision, m.Sequence, m.Name)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		added += n
		if n == 0 {
			var revision []byte
			var seq int64
			var name string
			e = tx.QueryRowContext(ctx, "SELECT revision,seq,name FROM catalog_member WHERE generation=? AND strand=?", generation, m.Strand).Scan(&revision, &seq, &name)
			if e != nil || !bytes.Equal(revision, m.Revision) || seq != m.Sequence || name != m.Name {
				return ErrUnsafe
			}
		}
	}
	res, e := tx.ExecContext(ctx, "UPDATE catalog_generation SET staged_count=staged_count+? WHERE id=? AND sealed=0 AND staged_count+?<=count", added, generation, added)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrUnsafe
	}
	return nil
}
func IterateMembers(ctx context.Context, tx *sql.Tx, generation []byte, fn func(Member) error) error {
	rows, e := tx.QueryContext(ctx, "SELECT strand,revision,seq,name FROM catalog_member WHERE generation=? ORDER BY strand", generation)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var m Member
		if e = rows.Scan(&m.Strand, &m.Revision, &m.Sequence, &m.Name); e != nil {
			return e
		}
		if e = fn(m); e != nil {
			return e
		}
	}
	return rows.Err()
}

// RejectRegression uses the previous sealed generation as an exact lower
// bound. The new complete generation must include every prior member and
// may not replace a pin's identity at the same sequence.
func RejectRegression(ctx context.Context, tx *sql.Tx, old, next []byte) error {
	if old == nil {
		return nil
	}
	g, e := ReadGeneration(ctx, tx, old)
	if e != nil || !g.Sealed {
		return ErrUnsafe
	}
	n, e := ReadGeneration(ctx, tx, next)
	if e != nil || !bytes.Equal(g.Collection, n.Collection) {
		return ErrUnsafe
	}
	var bad int
	e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_member p LEFT JOIN catalog_member n ON n.generation=? AND n.strand=p.strand WHERE p.generation=? AND (n.strand IS NULL OR n.seq<p.seq OR (n.seq=p.seq AND n.revision<>p.revision) OR (n.seq>p.seq AND n.revision=p.revision)))`, next, old).Scan(&bad)
	if e != nil {
		return e
	}
	if bad != 0 {
		return ErrRegression
	}
	return nil
}

// SealGeneration checks exact independent count and digest. digest must be
// recomputed by the workspace caller from IterateMembers in this same writer
// transaction. Publication (pointers, claims and marker deletion) is separate
// but must be within that transaction; a bare seal is never READY.
func SealGeneration(ctx context.Context, tx *sql.Tx, id, digest []byte, count int) error {
	g, e := ReadGeneration(ctx, tx, id)
	if e != nil {
		return e
	}
	var actual int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM catalog_member WHERE generation=?", id).Scan(&actual); e != nil {
		return e
	}
	if actual != count || count != g.Count || !bytes.Equal(g.Digest, digest) {
		return ErrUnsafe
	}
	r, e := tx.ExecContext(ctx, "UPDATE catalog_generation SET sealed=1 WHERE id=? AND staged_count=count", id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrUnsafe
	}
	return nil
}
func FinishObservation(ctx context.Context, tx *sql.Tx, path string, attempt []byte) error {
	g, e := ReadGeneration(ctx, tx, attempt)
	if e != nil || !g.Sealed {
		return ErrUnsafe
	}
	// A selected watermark must be published before the barrier disappears.
	var selected []byte
	if e = tx.QueryRowContext(ctx, "SELECT observed FROM collection WHERE id=? AND path=?", g.Collection, path).Scan(&selected); e != nil || !bytes.Equal(selected, attempt) {
		return ErrUnsafe
	}
	r, e := tx.ExecContext(ctx, "DELETE FROM catalog_observation WHERE path=? AND attempt=?", path, attempt)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrUnsafe
	}
	return nil
}
