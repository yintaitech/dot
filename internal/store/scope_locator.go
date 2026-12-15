package store

import (
	"context"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Exact labels are not unique. Only the caller's authorized matching
// scopes participate; zero or multiple matches share one denial result.
func findScope(ctx context.Context, tx pgx.Tx, actor Actor, repo, strand string) (history.Scope, error) {
	var s history.Scope
	rows, err := tx.Query(ctx, `SELECT s.repository_id,s.strand_id
 FROM dot.strands s JOIN dot.repositories r ON r.repository_id=s.repository_id
 WHERE r.name COLLATE "C"=$1 AND s.name COLLATE "C"=$2
 AND EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$3)
 AND (EXISTS(SELECT 1 FROM dot.repository_admins a WHERE a.repository_id=s.repository_id AND a.principal_id=$3)
 OR EXISTS(SELECT 1 FROM dot.strand_grants g WHERE g.repository_id=s.repository_id AND g.strand_id=s.strand_id AND g.principal_id=$3 AND g.role>=1))
 LIMIT 2`, repo, strand, sqlID(actor.Principal))
	if err != nil {
		return s, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var r, t pgtype.UUID
		if err := rows.Scan(&r, &t); err != nil {
			return history.Scope{}, err
		}
		if !r.Valid || !t.Valid {
			return history.Scope{}, history.ErrIntegrity
		}
		s = history.Scope{Repository: uuid(r), Strand: uuid(t)}
		n++
	}
	if err := rows.Err(); err != nil {
		return history.Scope{}, err
	}
	if n != 1 {
		return history.Scope{}, ErrUnavailable
	}
	return s, nil
}

func (a Authority) ResolveScope(ctx context.Context, repo, strand string) (history.Scope, error) {
	if !wire.ValidLocatorLabel(repo) || !wire.ValidLocatorLabel(strand) {
		return history.Scope{}, ErrInvalidInput
	}
	tx, err := beginAuthority(ctx, a.Conn)
	if err != nil {
		return history.Scope{}, err
	}
	defer tx.Rollback(ctx)
	s, err := findScope(ctx, tx, a.Actor, repo, strand)
	if err != nil {
		return history.Scope{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return history.Scope{}, err
	}
	if err := a.admitResolvedScope(ctx, s, repo, strand); err != nil {
		return history.Scope{}, err
	}
	return s, nil
}

func (a Authority) admitResolvedScope(ctx context.Context, s history.Scope, repo, strand string) error {
	return a.locked(ctx, s, false, Read, func(tx pgx.Tx, _ Role) error {
		actual, err := findScope(ctx, tx, a.Actor, repo, strand)
		if err != nil {
			return err
		}
		if actual != s {
			return ErrUnavailable
		}
		return nil
	})
}

func (a Authority) ServeScope(ctx context.Context, input io.Reader, output io.Writer, id wire.Identity) error {
	if id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	q, err := wire.ReadScopeRequest(input, id)
	if err != nil {
		return err
	}
	if err := wire.RequireEOF(input); err != nil {
		return err
	}
	s, err := a.ResolveScope(ctx, q.Repository, q.Strand)
	if err != nil {
		return err
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.admitResolvedScope(ctx, s, q.Repository, q.Strand)
	})
	return wire.WriteScopeEnd(sender.Send, q, wire.ScopeSelection{RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand)})
}
