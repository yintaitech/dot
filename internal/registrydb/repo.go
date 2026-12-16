package registrydb

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/yintaitech/dot/internal/history"
)

const RepoVersion = 4
const repoApplicationID = 0x444f544c

// The repository-local format has no global claim, collection, or catalogue
// tables. It contains metadata and independently recovering strand bindings.
var repoSchema = []string{
	`CREATE TABLE repo_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), instance_id TEXT NOT NULL, repository_id TEXT NOT NULL, config_digest TEXT NOT NULL, init_seal_digest TEXT NOT NULL DEFAULT '', format_version INTEGER NOT NULL CHECK(format_version=4)) STRICT`,
	`CREATE TABLE workspace (workspace_id TEXT PRIMARY KEY NOT NULL, name TEXT NOT NULL UNIQUE COLLATE BINARY, strand_id TEXT NOT NULL UNIQUE, phase TEXT NOT NULL CHECK(phase IN ('ADD_INTENT','CHECKOUT_INTENT','REGISTERED')), root_anchor BLOB, CHECK(phase!='REGISTERED' OR root_anchor IS NOT NULL)) STRICT`,
	`CREATE TABLE add_intent (workspace_id TEXT PRIMARY KEY NOT NULL REFERENCES workspace(workspace_id), request_id TEXT NOT NULL UNIQUE, body BLOB NOT NULL) STRICT`,
	`CREATE TABLE checkout_intent (workspace_id TEXT PRIMARY KEY NOT NULL REFERENCES workspace(workspace_id), body BLOB NOT NULL) STRICT`,
}

type RepoMeta struct{ Instance, Repository, ConfigDigest string }
type RepoDB struct {
	*DB
	Meta RepoMeta
}

func InitializeRepo(ctx context.Context, path string, m RepoMeta) (*RepoDB, error) {
	d, e := connect(path)
	if e != nil {
		return nil, e
	}
	fail := func(e error) (*RepoDB, error) { d.Close(); return nil, e }
	var n, v, a int
	if d.QueryRow(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n) != nil || n != 0 || d.QueryRow(ctx, "PRAGMA user_version").Scan(&v) != nil || v != 0 || d.QueryRow(ctx, "PRAGMA application_id").Scan(&a) != nil || a != 0 {
		return fail(ErrUnsafe)
	}
	var j string
	if d.QueryRow(ctx, "PRAGMA journal_mode=WAL").Scan(&j) != nil || j != "wal" {
		return fail(ErrUnsafe)
	}
	e = d.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range repoSchema {
			if _, e := tx.ExecContext(ctx, q); e != nil {
				return e
			}
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO repo_meta(singleton,instance_id,repository_id,config_digest,format_version) VALUES(1,?,?,?,4)", m.Instance, m.Repository, m.ConfigDigest); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id=%d", repoApplicationID)); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", RepoVersion))
		return e
	})
	if e != nil {
		return fail(e)
	}
	r := &RepoDB{d, m}
	if e = r.checkRepo(ctx); e != nil {
		return fail(e)
	}
	return r, nil
}
func OpenRepo(ctx context.Context, path string, m RepoMeta) (*RepoDB, error) {
	d, e := connect(path)
	if e != nil {
		return nil, e
	}
	r := &RepoDB{d, m}
	if e = r.checkRepo(ctx); e != nil {
		d.Close()
		return nil, e
	}
	return r, nil
}
func (d *RepoDB) checkRepo(ctx context.Context) error {
	var v, a, f, s, p, cap int
	var j string
	for _, x := range []struct {
		q    string
		d    *int
		want int
	}{{"PRAGMA user_version", &v, RepoVersion}, {"PRAGMA application_id", &a, repoApplicationID}, {"PRAGMA foreign_keys", &f, 1}, {"PRAGMA synchronous", &s, 2}, {"PRAGMA page_size", &p, 4096}, {"PRAGMA max_page_count", &cap, maxPages}} {
		if d.QueryRow(ctx, x.q).Scan(x.d) != nil || *x.d != x.want {
			return ErrUnsafe
		}
	}
	if d.QueryRow(ctx, "PRAGMA journal_mode").Scan(&j) != nil || j != "wal" {
		return ErrUnsafe
	}
	rows, e := d.Query(ctx, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL")
	if e != nil {
		return e
	}
	defer rows.Close()
	expected := map[string]bool{}
	for _, q := range repoSchema {
		expected[q] = true
	}
	for rows.Next() {
		var q string
		if rows.Scan(&q) != nil || !expected[q] {
			return ErrUnsafe
		}
		delete(expected, q)
	}
	if rows.Err() != nil || len(expected) != 0 {
		return ErrUnsafe
	}
	rows.Close()
	var m RepoMeta
	if d.QueryRow(ctx, "SELECT instance_id,repository_id,config_digest FROM repo_meta WHERE singleton=1").Scan(&m.Instance, &m.Repository, &m.ConfigDigest) != nil || m != d.Meta {
		return ErrUnsafe
	}
	return nil
}

type WorkspaceRow struct {
	ID, Name, Strand, Phase string
	Root                    []byte
}

func scanWorkspace(s interface{ Scan(...any) error }) (WorkspaceRow, error) {
	var w WorkspaceRow
	e := s.Scan(&w.ID, &w.Name, &w.Strand, &w.Phase, &w.Root)
	if e == nil {
		if !history.ValidStrandName(w.Name) {
			return WorkspaceRow{}, ErrUnsafe
		}
		if _, e = history.ParseUUID(w.ID); e != nil {
			return WorkspaceRow{}, ErrUnsafe
		}
		if _, e = history.ParseUUID(w.Strand); e != nil {
			return WorkspaceRow{}, ErrUnsafe
		}
	}
	return w, e
}
func (d *RepoDB) Workspace(ctx context.Context, name string) (WorkspaceRow, error) {
	return scanWorkspace(d.QueryRow(ctx, "SELECT workspace_id,name,strand_id,phase,root_anchor FROM workspace WHERE name=?", name))
}
func (d *RepoDB) Workspaces(ctx context.Context) ([]WorkspaceRow, error) {
	rows, e := d.Query(ctx, "SELECT workspace_id,name,strand_id,phase,root_anchor FROM workspace ORDER BY name LIMIT 200001")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []WorkspaceRow{}
	for rows.Next() {
		w, e := scanWorkspace(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, w)
		if len(out) > MaxClaims {
			return nil, ErrLimit
		}
	}
	return out, rows.Err()
}
func (d *RepoDB) VerifyRepo(ctx context.Context) error {
	var r string
	if d.QueryRow(ctx, "PRAGMA integrity_check").Scan(&r) != nil || r != "ok" {
		return ErrUnsafe
	}
	rows, e := d.Query(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return e
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		return ErrUnsafe
	}
	rows.Close()
	var n int
	if d.QueryRow(ctx, `SELECT count(*) FROM workspace w LEFT JOIN add_intent a USING(workspace_id) LEFT JOIN checkout_intent c USING(workspace_id) WHERE (w.phase='ADD_INTENT')<>(a.workspace_id IS NOT NULL) OR (w.phase='CHECKOUT_INTENT')<>(c.workspace_id IS NOT NULL)`).Scan(&n) != nil || n != 0 {
		return ErrUnsafe
	}
	_, e = d.Workspaces(ctx)
	return e
}
func (d *RepoDB) Checkpoint(ctx context.Context) error {
	var busy, frames, done int
	if e := d.QueryRow(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done); e != nil {
		return e
	}
	if busy != 0 || frames != done {
		return ErrUnsafe
	}
	return nil
}
func ReserveLocal(ctx context.Context, tx *sql.Tx, w WorkspaceRow) error {
	if !history.ValidStrandName(w.Name) {
		return ErrUnsafe
	}
	var n int
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM workspace").Scan(&n); e != nil {
		return e
	}
	if n >= MaxClaims {
		return ErrLimit
	}
	_, e := tx.ExecContext(ctx, "INSERT INTO workspace VALUES(?,?,?,?,?)", w.ID, w.Name, w.Strand, w.Phase, w.Root)
	return e
}

func (d *RepoDB) Seal(ctx context.Context) (string, error) {
	var s string
	e := d.QueryRow(ctx, "SELECT init_seal_digest FROM repo_meta WHERE singleton=1").Scan(&s)
	return s, e
}
func (d *RepoDB) SetSeal(ctx context.Context, seal string) error {
	return d.Write(ctx, func(tx *sql.Tx) error {
		r, e := tx.ExecContext(ctx, "UPDATE repo_meta SET init_seal_digest=? WHERE singleton=1 AND init_seal_digest=''", seal)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return ErrUnsafe
		}
		return nil
	})
}
