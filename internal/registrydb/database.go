// Package registrydb implements the protected client Registry's SQLite
// metadata transactions. The workspace coordinator owns filesystem anchors,
// scope validation, and the per-workspace acceptance records.
package registrydb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	Version           = 3
	MaxClaims         = 200000
	MaxCatalogMembers = 200000
	applicationID     = 0x444f5452 // DOTR
	maxPages          = 262144     // 1 GiB at 4096 bytes/page; independent of assets.
)

var ErrUnsafe = errors.New("unsafe registry database")
var ErrLimit = errors.New("registry membership quota exceeded")

// Statements are also the schema identity checked on every open. No caller
// may introduce schema objects, extensions, or arbitrary attached databases.
var schema = []string{
	`CREATE TABLE registry_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), registry_id BLOB NOT NULL CHECK(length(registry_id)=16), anchor TEXT NOT NULL, occupied INTEGER NOT NULL CHECK(occupied BETWEEN 0 AND 200000)) STRICT`,
	`CREATE TABLE collection (id BLOB PRIMARY KEY NOT NULL CHECK(length(id)=16), path TEXT NOT NULL UNIQUE COLLATE BINARY, body BLOB NOT NULL, plan BLOB, observed BLOB, blocked INTEGER NOT NULL CHECK(blocked IN (0,1))) STRICT`,
	`CREATE TABLE claim (path TEXT PRIMARY KEY NOT NULL COLLATE BINARY, workspace BLOB NOT NULL UNIQUE CHECK(length(workspace)=16), collection_id BLOB REFERENCES collection(id), strand BLOB CHECK(strand IS NULL OR length(strand)=16), phase TEXT NOT NULL CHECK(phase IN ('RESERVED','CREATING','INITIALIZING','REGISTERED')), body BLOB NOT NULL, CHECK((collection_id IS NULL)=(strand IS NULL)), UNIQUE(collection_id,strand)) STRICT`,
	`CREATE INDEX claim_collection_phase ON claim(collection_id,phase,path)`,
	`CREATE TABLE physical_binding (device TEXT NOT NULL, inode TEXT NOT NULL, mount TEXT NOT NULL, path TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('root','staged','slot','collection','collection-staged')), PRIMARY KEY(device,inode), UNIQUE(path,kind)) STRICT`,
	`CREATE TABLE catalog_observation (path TEXT PRIMARY KEY NOT NULL COLLATE BINARY, attempt BLOB NOT NULL UNIQUE CHECK(length(attempt)=16), scope BLOB NOT NULL, source_digest BLOB CHECK(source_digest IS NULL OR length(source_digest)=32), source_count INTEGER CHECK(source_count BETWEEN 0 AND 200000), CHECK((source_digest IS NULL)=(source_count IS NULL))) STRICT`,
	`CREATE TABLE catalog_retirement (path TEXT NOT NULL COLLATE BINARY, attempt BLOB PRIMARY KEY NOT NULL CHECK(length(attempt)=16), device TEXT NOT NULL, inode TEXT NOT NULL, mount TEXT NOT NULL) STRICT`,
	`CREATE INDEX catalog_retirement_path ON catalog_retirement(path,attempt)`,
	`CREATE TABLE catalog_generation (id BLOB PRIMARY KEY NOT NULL CHECK(length(id)=16), collection_id BLOB NOT NULL REFERENCES collection(id), count INTEGER NOT NULL CHECK(count BETWEEN 0 AND 200000), digest BLOB NOT NULL CHECK(length(digest)=32), sealed INTEGER NOT NULL CHECK(sealed IN (0,1)), staged_count INTEGER NOT NULL DEFAULT 0 CHECK(staged_count BETWEEN 0 AND count), UNIQUE(collection_id,id)) STRICT`,
	`CREATE TABLE catalog_member (generation BLOB NOT NULL REFERENCES catalog_generation(id), strand BLOB NOT NULL CHECK(length(strand)=16), revision BLOB NOT NULL CHECK(length(revision)=16), seq INTEGER NOT NULL CHECK(seq BETWEEN 0 AND 100000), name TEXT NOT NULL, PRIMARY KEY(generation,strand)) STRICT, WITHOUT ROWID`,
}

// DB has a single connection so transaction PRAGMAs and ordering are
// deterministic. SQLite itself serializes writers across processes.
type DB struct{ db *sql.DB }

func connect(path string) (*DB, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrUnsafe
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "rw") // caller must create the exclusive empty inode for initialization.
	q.Set("_txlock", "immediate")
	for _, p := range []string{"busy_timeout(5000)", "foreign_keys(ON)", "synchronous(FULL)", "trusted_schema(OFF)", "wal_autocheckpoint(1000)", "journal_size_limit(67108864)", "max_page_count(262144)"} {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return &DB{db}, nil
}
func (d *DB) Close() error { return d.db.Close() }

func Initialize(ctx context.Context, path string, id []byte, anchor string) (*DB, error) {
	if len(id) != 16 || anchor == "" {
		return nil, ErrUnsafe
	}
	d, err := connect(path)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*DB, error) { d.Close(); return nil, e }
	// Never rewrite an existing database even if it has no user records.
	var n, v, a int
	if err = d.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil || n != 0 {
		return fail(ErrUnsafe)
	}
	if err = d.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v != 0 {
		return fail(ErrUnsafe)
	}
	if err = d.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&a); err != nil || a != 0 {
		return fail(ErrUnsafe)
	}
	var journal string
	if err = d.db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journal); err != nil || journal != "wal" {
		return fail(ErrUnsafe)
	}
	err = d.Write(ctx, func(tx *sql.Tx) error {
		for _, stmt := range schema {
			if _, e := tx.ExecContext(ctx, stmt); e != nil {
				return e
			}
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO registry_meta VALUES(1,?,?,0)", id, anchor); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id=%d", applicationID)); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", Version))
		return e
	})
	if err != nil {
		return fail(err)
	}
	if err = d.check(ctx, anchor); err != nil {
		return fail(err)
	}
	return d, nil
}
func Open(ctx context.Context, path, anchor string) (*DB, error) {
	d, err := connect(path)
	if err != nil {
		return nil, err
	}
	if err = d.check(ctx, anchor); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}
func (d *DB) check(ctx context.Context, anchor string) error {
	var v, a, f, s, p, cap int
	var j string
	for _, q := range []struct {
		query string
		out   *int
		want  int
	}{
		{"PRAGMA user_version", &v, Version}, {"PRAGMA application_id", &a, applicationID}, {"PRAGMA foreign_keys", &f, 1}, {"PRAGMA synchronous", &s, 2}, {"PRAGMA page_size", &p, 4096}, {"PRAGMA max_page_count", &cap, maxPages},
	} {
		if e := d.db.QueryRowContext(ctx, q.query).Scan(q.out); e != nil || *q.out != q.want {
			return ErrUnsafe
		}
	}
	if e := d.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&j); e != nil || j != "wal" {
		return ErrUnsafe
	}
	rows, e := d.db.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY name")
	if e != nil {
		return e
	}
	defer rows.Close()
	expected := map[string]bool{}
	for _, s := range schema {
		expected[s] = true
	}
	for rows.Next() {
		var stmt string
		if e = rows.Scan(&stmt); e != nil || !expected[stmt] {
			return ErrUnsafe
		}
		delete(expected, stmt)
	}
	if rows.Err() != nil || len(expected) != 0 {
		return ErrUnsafe
	}
	rows.Close()
	var got string
	var id []byte
	var occupied int
	if e = d.db.QueryRowContext(ctx, "SELECT registry_id,anchor,occupied FROM registry_meta WHERE singleton=1").Scan(&id, &got, &occupied); e != nil || len(id) != 16 || got != anchor || occupied < 0 || occupied > MaxClaims {
		return ErrUnsafe
	}
	return nil
}

// WithWriteTrace records exact driver call boundaries for isolated contention
// calibration. Application callers supply no hook.
type writeTraceKey struct{}

func WithWriteTrace(ctx context.Context, fn func(string)) context.Context {
	return context.WithValue(ctx, writeTraceKey{}, fn)
}
func (d *DB) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	hook, _ := ctx.Value(writeTraceKey{}).(func(string))
	if hook != nil {
		hook("attempt")
	}
	tx, e := d.db.BeginTx(ctx, nil)
	if e != nil {
		if hook != nil {
			hook("begin-failed")
		}
		return e
	}
	if hook != nil {
		hook("acquired")
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	// If commit is uncertain the caller must reopen and read exact durable
	// identities. Never retry a different reservation based on this error.
	if hook != nil {
		hook("commit-start")
	}
	e = tx.Commit()
	if hook != nil {
		hook("commit-return")
	}
	return e
}

// Read uses the driver's deferred, read-only begin mode. It never
// acquires the serialized writer admission lock for a metadata snapshot.
func (d *DB) Read(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, e := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	return fn(tx)
}
func (d *DB) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.db.QueryContext(ctx, q, args...)
}
func (d *DB) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return d.db.QueryRowContext(ctx, q, args...)
}

// Verify is an explicit full integrity and count oracle, not point lookup.
func (d *DB) Verify(ctx context.Context) error {
	var result string
	if e := d.db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); e != nil || result != "ok" {
		return ErrUnsafe
	}
	rows, e := d.db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return e
	}
	if rows.Next() {
		rows.Close()
		return ErrUnsafe
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	var occupied, actual int
	if e = d.db.QueryRowContext(ctx, "SELECT occupied,(SELECT count(*) FROM claim) FROM registry_meta WHERE singleton=1").Scan(&occupied, &actual); e != nil || occupied != actual {
		return ErrUnsafe
	}
	// Selected pointers must refer to the same collection's complete
	// immutable generation. Staged row counts must agree independently.
	for _, query := range []string{
		`SELECT EXISTS(SELECT 1 FROM catalog_retirement r JOIN catalog_observation o ON o.attempt=r.attempt)`,
		`SELECT EXISTS(SELECT 1 FROM collection c LEFT JOIN catalog_generation p ON p.id=c.plan LEFT JOIN catalog_generation o ON o.id=c.observed WHERE (c.plan IS NOT NULL AND (p.id IS NULL OR p.collection_id<>c.id OR p.sealed<>1)) OR (c.observed IS NOT NULL AND (o.id IS NULL OR o.collection_id<>c.id OR o.sealed<>1)))`,
		`SELECT EXISTS(SELECT 1 FROM catalog_generation g WHERE g.staged_count<>(SELECT count(*) FROM catalog_member m WHERE m.generation=g.id) OR (g.sealed=1 AND g.staged_count<>g.count))`,
		`SELECT EXISTS(SELECT 1 FROM physical_binding p LEFT JOIN claim w ON w.path=p.path LEFT JOIN collection c ON c.path=p.path WHERE (p.kind IN ('root','slot','staged') AND w.path IS NULL) OR (p.kind IN ('collection','collection-staged') AND c.path IS NULL))`,
	} {
		var bad int
		if e = d.db.QueryRowContext(ctx, query).Scan(&bad); e != nil || bad != 0 {
			return ErrUnsafe
		}
	}
	return nil
}

// ReserveClaims must run in the same writer transaction as publication of
// the admitted collection plan. A path remains occupied across all phases;
// conversion never alters the account. No ignored conflict can steal a claim.
type Claim struct {
	Path                          string
	Workspace, Collection, Strand []byte
	Phase                         string
	Body                          []byte
}

func scanClaim(row interface{ Scan(...any) error }) (Claim, error) {
	var c Claim
	e := row.Scan(&c.Path, &c.Workspace, &c.Collection, &c.Strand, &c.Phase, &c.Body)
	return c, e
}

const claimColumns = "path,workspace,collection_id,strand,phase,body"

func (d *DB) Claim(ctx context.Context, path string) (Claim, error) {
	return scanClaim(d.QueryRow(ctx, "SELECT "+claimColumns+" FROM claim WHERE path=?", path))
}
func ClaimsIn(ctx context.Context, tx *sql.Tx, path string) (Claim, error) {
	return scanClaim(tx.QueryRowContext(ctx, "SELECT "+claimColumns+" FROM claim WHERE path=?", path))
}
func ReserveClaims(ctx context.Context, tx *sql.Tx, claims []Claim) error {
	return ReserveClaimsLimit(ctx, tx, claims, MaxClaims)
}
func ReserveClaimsLimit(ctx context.Context, tx *sql.Tx, claims []Claim, limit int) error {
	if limit < 1 || limit > MaxClaims || len(claims) > limit {
		return ErrLimit
	}
	if len(claims) == 0 {
		return nil
	}
	// Update the counter before insertion inside the same transaction. No
	// caller uses len(materialized) or a check outside the writer lock.
	r, e := tx.ExecContext(ctx, "UPDATE registry_meta SET occupied=occupied+? WHERE singleton=1 AND occupied<=?", len(claims), limit-len(claims))
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrLimit
	}
	stmt, e := tx.PrepareContext(ctx, "INSERT INTO claim("+claimColumns+") VALUES(?,?,?,?,?,?)")
	if e != nil {
		return e
	}
	defer stmt.Close()
	for _, c := range claims {
		if !validPath(c.Path) || len(c.Workspace) != 16 || len(c.Body) == 0 {
			return ErrUnsafe
		}
		if _, e = stmt.ExecContext(ctx, c.Path, c.Workspace, c.Collection, c.Strand, c.Phase, c.Body); e != nil {
			return e
		}
	}
	return nil
}
func validPath(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/" && !strings.ContainsRune(p, 0) && utf8.ValidString(p) && len(p) <= 4096
}
func ConvertClaim(ctx context.Context, tx *sql.Tx, path string, id []byte, from, to string, body []byte) error {
	if len(body) == 0 {
		return ErrUnsafe
	}
	if !(from == "RESERVED" && (to == "CREATING" || to == "INITIALIZING") || from == "CREATING" && (to == "CREATING" || to == "INITIALIZING") || from == "INITIALIZING" && to == "REGISTERED") {
		return ErrUnsafe
	}
	r, e := tx.ExecContext(ctx, "UPDATE claim SET phase=?,body=? WHERE path=? AND workspace=? AND phase=?", to, body, path, id, from)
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
