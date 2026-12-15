package store

import (
	"context"
	"errors"
	"github.com/yintaitech/dot/internal/e4metrics"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

// Actor is supplied exclusively by the trusted host identity adapter.
// It is not a field decoded from a client request. E3 supplies that adapter.
type Actor struct{ Principal history.UUID }
type Role int16

const (
	NoRole Role = iota
	Read
	Write
	Admin
)

type Authority struct {
	Conn  *pgx.Conn
	Actor Actor
}

func beginAuthority(ctx context.Context, conn *pgx.Conn) (pgx.Tx, error) {
	tx, e := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadWrite})
	if e != nil {
		return nil, e
	}
	// Fixed L1 timeout/durability settings, not caller-controlled SQL.
	if _, e = tx.Exec(ctx, "SET LOCAL lock_timeout = '30s'; SET LOCAL statement_timeout = '300s'; SET LOCAL synchronous_commit = on"); e != nil {
		tx.Rollback(ctx)
		return nil, e
	}
	return tx, nil
}
func lockRepository(ctx context.Context, tx pgx.Tx, repo history.UUID, exclusive bool) error {
	defer e4metrics.Start("repository_lock_acquire").Done()
	q := "SELECT 1 FROM dot.repositories WHERE repository_id=$1 FOR SHARE"
	if exclusive {
		q = "SELECT 1 FROM dot.repositories WHERE repository_id=$1 FOR UPDATE"
	}
	var exists int
	e := tx.QueryRow(ctx, q, sqlID(repo)).Scan(&exists)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrUnavailable
	}
	return e
}
func lockStrand(ctx context.Context, tx pgx.Tx, s history.Scope, exclusive bool) error {
	defer e4metrics.Start("strand_lock_acquire").Done()
	q := "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR SHARE"
	if exclusive {
		q = "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR UPDATE"
	}
	var exists int
	e := tx.QueryRow(ctx, q, scopeArgs(s)...).Scan(&exists)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrUnavailable
	}
	return e
}

// Called only after scope locks, in a separate statement at READ COMMITTED.
// A repository Admin is inherited; direct role cannot override it.
func effectiveRole(ctx context.Context, tx pgx.Tx, s history.Scope, actor Actor) (Role, error) {
	defer e4metrics.Start("authorization").Done()
	var exists, repoAdmin bool
	var direct int16
	e := tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$3),
 EXISTS(SELECT 1 FROM dot.repository_admins WHERE repository_id=$1 AND principal_id=$3),
 COALESCE((SELECT role FROM dot.strand_grants WHERE repository_id=$1 AND strand_id=$2 AND principal_id=$3),0)`, append(scopeArgs(s), sqlID(actor.Principal))...).Scan(&exists, &repoAdmin, &direct)
	if e != nil {
		return NoRole, e
	}
	if !exists {
		return NoRole, nil
	}
	if direct < 0 || direct > 3 {
		return NoRole, corrupt("grant role")
	}
	if repoAdmin {
		return Admin, nil
	}
	return Role(direct), nil
}
func (a Authority) locked(ctx context.Context, s history.Scope, exclusive bool, minimum Role, fn func(pgx.Tx, Role) error) error {
	tx, e := beginAuthority(ctx, a.Conn)
	if e != nil {
		return e
	}
	var hold e4metrics.Span
	defer func() { tx.Rollback(ctx); hold.Done() }()
	// Never upgrade: parent first, separate child statement, then fresh role.
	if e = lockRepository(ctx, tx, s.Repository, false); e != nil {
		return e
	}
	if exclusive {
		hold = e4metrics.Start("scope_write_hold")
	} else {
		hold = e4metrics.Start("scope_read_hold")
	}
	if e = lockStrand(ctx, tx, s, exclusive); e != nil {
		return e
	}
	role, e := effectiveRole(ctx, tx, s, a.Actor)
	if e != nil {
		return e
	}
	if role < minimum {
		return ErrUnavailable
	}
	if e = fn(tx, role); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// AdmitRead authorizes one short admission only. It never caches a grant,
// performs network I/O or authorizes subsequent frames.
func (a Authority) AdmitRead(ctx context.Context, s history.Scope) error {
	return a.locked(ctx, s, false, Read, func(pgx.Tx, Role) error { return nil })
}

// AdmitResult checks current owner/role for one result admission. Actual
// result lookup and pin/verification must still be integrated in E2.
func (a Authority) AdmitResult(ctx context.Context, s history.Scope, owner history.UUID) error {
	return a.locked(ctx, s, false, Write, func(_ pgx.Tx, role Role) error {
		if owner != a.Actor.Principal && role != Admin {
			return ErrUnavailable
		}
		return nil
	})
}

// SetStrandGrant supports direct grants/revoke. NoRole deletes only a direct
// grant; inherited Admin remains effective. Actor identity is host-controlled.
func (a Authority) SetStrandGrant(ctx context.Context, s history.Scope, target history.UUID, role Role) error {
	if role < NoRole || role > Admin {
		return ErrInvalidInput
	}
	return a.locked(ctx, s, true, Admin, func(tx pgx.Tx, _ Role) error {
		var exists bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1)", sqlID(target)).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			return ErrUnavailable
		}
		args := append(scopeArgs(s), sqlID(target))
		if role == NoRole {
			_, e := tx.Exec(ctx, "DELETE FROM dot.strand_grants WHERE repository_id=$1 AND strand_id=$2 AND principal_id=$3", args...)
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO dot.strand_grants(repository_id,strand_id,principal_id,role) VALUES($1,$2,$3,$4)
 ON CONFLICT(repository_id,strand_id,principal_id) DO UPDATE SET role=EXCLUDED.role`, append(args, int16(role))...)
		return e
	})
}
func (a Authority) SetRepositoryAdmin(ctx context.Context, repo, target history.UUID, grant bool) error {
	tx, e := beginAuthority(ctx, a.Conn)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = lockRepository(ctx, tx, repo, true); e != nil {
		return e
	}
	var allowed, exists bool
	e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dot.repository_admins WHERE repository_id=$1 AND principal_id=$2 AND EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$2)), EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$3)`, sqlID(repo), sqlID(a.Actor.Principal), sqlID(target)).Scan(&allowed, &exists)
	if e != nil {
		return e
	}
	if !allowed || !exists {
		return ErrUnavailable
	}
	if grant {
		_, e = tx.Exec(ctx, "INSERT INTO dot.repository_admins(repository_id,principal_id) VALUES($1,$2) ON CONFLICT DO NOTHING", sqlID(repo), sqlID(target))
	} else {
		_, e = tx.Exec(ctx, "DELETE FROM dot.repository_admins WHERE repository_id=$1 AND principal_id=$2", sqlID(repo), sqlID(target))
	}
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
