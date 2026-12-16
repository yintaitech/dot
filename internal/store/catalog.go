package store

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
)

// Labels are not identity. Preserve valid text exactly; no lookup by label.
func validLabel(s string) bool { return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// BootstrapRepository requires a dedicated bootstrap-role connection. The
// initial admin must already be registered by the operator.
func BootstrapRepository(ctx context.Context, conn *pgx.Conn, name string, owner history.UUID) (history.UUID, error) {
	return bootstrapRepository(ctx, conn, name, owner, beginAuthority)
}

type bootstrapBegin func(context.Context, *pgx.Conn) (pgx.Tx, error)

func bootstrapRepository(ctx context.Context, conn *pgx.Conn, name string, owner history.UUID, begin bootstrapBegin) (history.UUID, error) {
	namespace, name, valid := history.SplitRepositoryName(name)
	if !valid {
		return history.UUID{}, ErrInvalidInput
	}
	tx, e := begin(ctx, conn)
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
	var namespaceID pgtype.UUID
	if e = tx.QueryRow(ctx, "SELECT namespace_id FROM dot.namespaces WHERE name=$1", namespace).Scan(&namespaceID); e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			return history.UUID{}, ErrUnavailable
		}
		return history.UUID{}, e
	}
	if tag, err := tx.Exec(ctx, "INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES($1,$2,$3)", sqlID(id), name, namespaceID); err != nil {
		return history.UUID{}, err
	} else if tag.RowsAffected() != 1 {
		return history.UUID{}, bootstrapNoChange(ctx, tx)
	}
	if tag, e := tx.Exec(ctx, "INSERT INTO dot.repository_grants(repository_id,principal_id,role) VALUES($1,$2,3)", sqlID(id), sqlID(owner)); e != nil {
		return history.UUID{}, e
	} else if tag.RowsAffected() != 1 {
		return history.UUID{}, bootstrapNoChange(ctx, tx)
	}
	if e = tx.Commit(ctx); e != nil {
		return history.UUID{}, disclosureError(e)
	}
	return id, nil
}

// CreateStrand requires current Repository Operator or Admin.
// Parent FOR UPDATE precedes a fresh authorization statement. Genesis and
// head are published atomically; no global history or child ACL is synthesized.
func (a Authority) CreateStrand(ctx context.Context, repo history.UUID, name string) (history.Scope, Pin, error) {
	if !history.ValidStrandName(name) {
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
	if e = requireRepositoryRole(ctx, tx, repo, a.Actor, Operator); e != nil {
		return history.Scope{}, Pin{}, e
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

// BootstrapNamespace is available only through the trusted host bootstrap role.
func BootstrapNamespace(ctx context.Context, conn *pgx.Conn, name string) (history.UUID, error) {
	return bootstrapNamespace(ctx, conn, name, beginAuthority)
}
func bootstrapNamespace(ctx context.Context, conn *pgx.Conn, name string, begin bootstrapBegin) (history.UUID, error) {
	if !history.ValidRepositoryComponent(name) {
		return history.UUID{}, ErrInvalidInput
	}
	id, e := history.AllocateUUID()
	if e != nil {
		return history.UUID{}, e
	}
	tx, e := begin(ctx, conn)
	if e != nil {
		return history.UUID{}, e
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, "INSERT INTO dot.namespaces(namespace_id,name) VALUES($1,$2)", sqlID(id), name)
	if e != nil {
		return history.UUID{}, e
	}
	if tag.RowsAffected() != 1 {
		return history.UUID{}, bootstrapNoChange(ctx, tx)
	}
	if e = tx.Commit(ctx); e != nil {
		return history.UUID{}, disclosureError(e)
	}

	return id, nil
}

// Distinguish a verified rollback of a silently suppressed write from an
// indeterminate transaction. A UUID allocation is never proof of a mutation.
func bootstrapNoChange(ctx context.Context, tx pgx.Tx) error {
	if err := tx.Rollback(ctx); err != nil {
		return ErrUnknown
	}
	return history.ErrIntegrity
}
