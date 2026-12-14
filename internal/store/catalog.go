package store

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

// Labels are not identity. Preserve valid text exactly; no lookup by label.
func validLabel(s string) bool { return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// BootstrapRepository is host-operator-only. Its connection must be the
// dedicated bootstrap role, not a remotely exposed runtime capability.
// The initial owner must already be registered by the operator.
func BootstrapRepository(ctx context.Context, conn *pgx.Conn, name string, owner history.UUID) (history.UUID, error) {
	if !validLabel(name) {
		return history.UUID{}, ErrInvalidInput
	}
	tx, e := beginAuthority(ctx, conn)
	if e != nil {
		return history.UUID{}, e
	}
	defer tx.Rollback(ctx)
	var exists bool
	if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1)", sqlID(owner)).Scan(&exists); e != nil {
		return history.UUID{}, e
	}
	if !exists {
		return history.UUID{}, ErrUnavailable
	}
	id, e := history.AllocateUUID()
	if e != nil {
		return history.UUID{}, e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.repositories(repository_id,name) VALUES($1,$2)", sqlID(id), name); e != nil {
		return history.UUID{}, e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.repository_admins(repository_id,principal_id) VALUES($1,$2)", sqlID(id), sqlID(owner)); e != nil {
		return history.UUID{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return history.UUID{}, disclosureError(e)
	}
	return id, nil
}

// CreateStrand requires current Repository Admin, not Strand Admin.
// Parent FOR UPDATE precedes a fresh authorization statement. Genesis and
// head are published atomically; no global history or child ACL is synthesized.
func (a Authority) CreateStrand(ctx context.Context, repo history.UUID, name string) (history.Scope, Pin, error) {
	if !validLabel(name) {
		return history.Scope{}, Pin{}, ErrInvalidInput
	}
	tx, e := beginAuthority(ctx, a.Conn)
	if e != nil {
		return history.Scope{}, Pin{}, e
	}
	defer tx.Rollback(ctx)
	if e = lockRepository(ctx, tx, repo, true); e != nil {
		return history.Scope{}, Pin{}, e
	}
	var allowed bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.repository_admins a JOIN dot.principals p ON p.principal_id=a.principal_id WHERE a.repository_id=$1 AND a.principal_id=$2)`, sqlID(repo), sqlID(a.Actor.Principal)).Scan(&allowed); e != nil {
		return history.Scope{}, Pin{}, e
	}
	if !allowed {
		return history.Scope{}, Pin{}, ErrUnavailable
	}
	strand, e := history.AllocateUUID()
	if e != nil {
		return history.Scope{}, Pin{}, e
	}
	rid, e := history.AllocateUUID()
	if e != nil {
		return history.Scope{}, Pin{}, e
	}
	s := history.Scope{Repository: repo, Strand: strand}
	p := Pin{rid, 0}
	d, e := history.Commitment(s, history.Revision{ID: rid}, nil)
	if e != nil {
		return history.Scope{}, Pin{}, e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES($1,$2,$3,0)", append(scopeArgs(s), name)...); e != nil {
		return history.Scope{}, Pin{}, e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES($1,$2,0,$3,0,$4)", append(scopeArgs(s), sqlID(rid), d[:])...); e != nil {
		return history.Scope{}, Pin{}, e
	}
	if _, _, e = load(ctx, tx, s, p, nil); e != nil {
		return history.Scope{}, Pin{}, e
	}
	if _, e = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); e != nil {
		return history.Scope{}, Pin{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return history.Scope{}, Pin{}, disclosureError(e)
	}
	if e = a.AdmitRead(ctx, s); e != nil {
		return history.Scope{}, Pin{}, disclosureError(e)
	}
	return s, p, nil
}
