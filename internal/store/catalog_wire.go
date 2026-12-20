package store

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func roleText(role Role) string {
	switch role {
	case Operator:
		return "operator"
	case Admin:
		return "admin"
	}
	return ""
}

func (a Authority) catalogAdmin(ctx context.Context, repo history.UUID, f func(pgx.Tx) error) error {
	tx, err := beginAuthority(ctx, a.Conn)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockRepository(ctx, tx, repo, false); err != nil {
		return err
	}
	if err := requireRepositoryRole(ctx, tx, repo, a.Actor, Admin); err != nil {
		return err
	}
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Select only effective authorized scope identities. Then take normal
// ordered scope locks and read each current head/role in fresh statements.
// A revoked selection aborts rather than returning a partial catalog.
func (a Authority) listStrands(ctx context.Context, repo string) ([]wire.CatalogStrand, error) {
	var filter any
	if repo != "" {
		id, _ := history.ParseUUID(repo)
		filter = sqlID(id)
	}
	tx, err := beginAuthority(ctx, a.Conn)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT s.repository_id,s.strand_id FROM dot.strands s
 WHERE ($2::uuid IS NULL OR s.repository_id=$2)
 AND EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1)
 AND EXISTS(SELECT 1 FROM dot.repository_grants g WHERE g.repository_id=s.repository_id AND g.principal_id=$1 AND g.role IN(2,3))
 ORDER BY s.repository_id,s.strand_id LIMIT $3`, sqlID(a.Actor.Principal), filter, wire.MaxCatalogRows+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scopes := []history.Scope{}
	for rows.Next() {
		var r, s pgtype.UUID
		if err := rows.Scan(&r, &s); err != nil {
			return nil, err
		}
		if !r.Valid || !s.Valid {
			return nil, history.ErrIntegrity
		}
		scopes = append(scopes, history.Scope{Repository: uuid(r), Strand: uuid(s)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(scopes) > wire.MaxCatalogRows {
		return nil, history.ErrLimit
	}
	out := make([]wire.CatalogStrand, 0, len(scopes))
	if len(scopes) == 0 && repo != "" {
		id, _ := history.ParseUUID(repo)
		if err := lockRepository(ctx, tx, id, false); err != nil {
			return nil, err
		}
		if err := requireRepositoryRole(ctx, tx, id, a.Actor, Operator); err != nil {
			return nil, err
		}
	}
	for _, s := range scopes {
		if err := lockRepository(ctx, tx, s.Repository, false); err != nil {
			return nil, err
		}
		if err := lockStrand(ctx, tx, s, false); err != nil {
			return nil, err
		}
		role, err := effectiveRole(ctx, tx, s, a.Actor)
		if err != nil {
			return nil, err
		}
		if role < Operator {
			return nil, ErrUnavailable
		}
		p, err := head(ctx, tx, s)
		if err != nil {
			return nil, err
		}
		row, err := catalogStrand(ctx, tx, s, p, role)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func catalogStrand(ctx context.Context, tx pgx.Tx, s history.Scope, p Pin, role Role) (wire.CatalogStrand, error) {
	row := wire.CatalogStrand{RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand),
		RevisionID: wireUUID(p.ID), Sequence: strconv.FormatUint(p.Sequence, 10), Role: roleText(role)}
	err := tx.QueryRow(ctx, `SELECT n.name||'/'||r.name,s.name FROM dot.strands s JOIN dot.repositories r USING(repository_id) JOIN dot.namespaces n USING(namespace_id)
 WHERE (s.repository_id,s.strand_id)=($1,$2)`, scopeArgs(s)...).Scan(&row.RepositoryName, &row.Name)
	return row, err
}

func (a Authority) admitCatalog(ctx context.Context, q wire.CatalogRequest, r wire.CatalogResult) error {
	repo, _ := history.ParseUUID(q.RepositoryID)
	strand, _ := history.ParseUUID(q.StrandID)
	s := history.Scope{Repository: repo, Strand: strand}
	switch q.Operation {
	case "repository_catalog", wire.RepositoryCatalogMetadataOperation:
		if r.Repository == nil {
			return ErrUnavailable
		}
		rid, err := history.ParseUUID(r.Repository.RepositoryID)
		if err != nil {
			return ErrUnavailable
		}
		tx, err := beginAuthority(ctx, a.Conn)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if err = lockRepository(ctx, tx, rid, false); err != nil {
			return err
		}
		role, err := repositoryRole(ctx, tx, rid, a.Actor)
		if err != nil {
			return err
		}
		if role < Operator || roleText(role) != r.Repository.Role {
			return ErrUnavailable
		}
		return tx.Commit(ctx)
	case "repository_admit_v1", "strand_find_v1":
		return a.admitRepository(ctx, repo)
	case "verify":
		return a.AdmitRead(ctx, s)
	case "admin_list", "admin_grant", "admin_revoke":
		return a.catalogAdmin(ctx, repo, func(pgx.Tx) error { return nil })
	case "strand_create", "strand_list":
		// Reauthorize the entire selected result for every protected
		// frame, including END. No lock is retained during transmission.
		tx, err := beginAuthority(ctx, a.Conn)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if len(r.Strands) == 0 && q.RepositoryID != "" {
			if err := lockRepository(ctx, tx, repo, false); err != nil {
				return err
			}
			if err := requireRepositoryRole(ctx, tx, repo, a.Actor, Operator); err != nil {
				return err
			}
		}
		for _, row := range r.Strands {
			rid, _ := history.ParseUUID(row.RepositoryID)
			sid, _ := history.ParseUUID(row.StrandID)
			scope := history.Scope{Repository: rid, Strand: sid}
			if err := lockRepository(ctx, tx, rid, false); err != nil {
				return err
			}
			if err := lockStrand(ctx, tx, scope, false); err != nil {
				return err
			}
			role, err := effectiveRole(ctx, tx, scope, a.Actor)
			if err != nil {
				return err
			}
			if role < Operator || roleText(role) != row.Role {
				return ErrUnavailable
			}
		}
		return tx.Commit(ctx)
	}
	return ErrInvalidInput
}

func (a Authority) listGrants(ctx context.Context, repo history.UUID) ([]wire.CatalogGrant, error) {
	out := []wire.CatalogGrant{}
	err := a.catalogAdmin(ctx, repo, func(tx pgx.Tx) error {
		query := `SELECT principal_id,role,'repository' AS source FROM dot.repository_grants WHERE repository_id=$1 ORDER BY principal_id LIMIT 100001`
		args := []any{sqlID(repo)}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p pgtype.UUID
			var role int16
			var source string
			if err := rows.Scan(&p, &role, &source); err != nil {
				return err
			}
			if !p.Valid || roleText(Role(role)) == "" {
				return history.ErrIntegrity
			}
			out = append(out, wire.CatalogGrant{PrincipalID: wireUUID(uuid(p)), Role: roleText(Role(role)), Source: source})
			if len(out) > wire.MaxCatalogRows {
				return history.ErrLimit
			}
		}
		return rows.Err()
	})
	return out, err
}

func (a Authority) runCatalog(ctx context.Context, q wire.CatalogRequest) (wire.CatalogResult, error) {
	out := wire.CatalogResult{Query: q, Strands: []wire.CatalogStrand{}, Grants: []wire.CatalogGrant{}}
	repo, _ := history.ParseUUID(q.RepositoryID)
	strand, _ := history.ParseUUID(q.StrandID)
	s := history.Scope{Repository: repo, Strand: strand}
	var err error
	switch q.Operation {
	case "repository_catalog", wire.RepositoryCatalogMetadataOperation:
		out.Repository, out.Strands, err = a.repositoryCatalog(ctx, q)
	case "repository_admit_v1":
		err = a.admitRepository(ctx, repo)
	case "strand_find_v1":
		err = func() error {
			tx, e := beginAuthority(ctx, a.Conn)
			if e != nil {
				return e
			}
			defer tx.Rollback(ctx)
			if e = lockRepository(ctx, tx, repo, false); e != nil {
				return e
			}
			role, e := repositoryRole(ctx, tx, repo, a.Actor)
			if e != nil {
				return e
			}
			if role < Operator {
				return ErrUnavailable
			}
			var sid pgtype.UUID
			e = tx.QueryRow(ctx, `SELECT strand_id FROM dot.strands WHERE repository_id=$1 AND name COLLATE "C"=$2`, sqlID(repo), q.Name).Scan(&sid)
			if errors.Is(e, pgx.ErrNoRows) {
				return ErrUnavailable
			}
			if e != nil || !sid.Valid {
				return history.ErrIntegrity
			}
			sc := history.Scope{Repository: repo, Strand: uuid(sid)}
			p, e := head(ctx, tx, sc)
			if e != nil {
				return e
			}
			row, e := catalogStrand(ctx, tx, sc, p, role)
			if e != nil {
				return e
			}
			out.Strands = append(out.Strands, row)
			return tx.Commit(ctx)
		}()
	case "strand_list":
		out.Strands, err = a.listStrands(ctx, q.RepositoryID)
	case "strand_create":
		created, p, e := a.CreateStrand(ctx, repo, q.Name)
		if e != nil {
			return out, e
		}
		// Mutation is committed. Any later failure is incomplete, not
		// a statement that the Strand was not created.
		err = a.locked(ctx, created, false, Operator, func(tx pgx.Tx, role Role) error {
			row, e := catalogStrand(ctx, tx, created, p, role)
			if e == nil {
				out.Strands = append(out.Strands, row)
			}
			return e
		})
		if err != nil {
			return out, ErrUnknown
		}
	case "verify":
		if err := a.AdmitRead(ctx, s); err != nil {
			return out, err
		}
		err = (Reader{Conn: a.Conn}).read(ctx, func(tx pgx.Tx) error {
			p, e := head(ctx, tx, s)
			if e != nil {
				return e
			}
			if e := verifyScope(ctx, tx, s); e != nil {
				return e
			}
			out.Pin = &wire.LogPin{RevisionID: wireUUID(p.ID), Sequence: strconv.FormatUint(p.Sequence, 10)}
			return nil
		})
	case "admin_list":
		out.Grants, err = a.listGrants(ctx, repo)
	case "admin_grant", "admin_revoke":
		target, _ := history.ParseUUID(q.PrincipalID)
		if q.StrandID != "" {
			return out, ErrInvalidInput
		}
		role := NoRole
		if q.Operation == "admin_grant" {
			switch q.Role {
			case "operator":
				role = Operator
			case "admin":
				role = Admin
			default:
				return out, ErrInvalidInput
			}
		}
		err = a.SetRepositoryGrant(ctx, repo, target, role)
	default:
		return out, ErrInvalidInput
	}
	return out, err
}

func (a Authority) ServeCatalog(ctx context.Context, input io.Reader, output io.Writer, id wire.Identity) error {
	if id.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	q, err := wire.ReadCatalogRequest(input, id)
	if err != nil || wire.RequireEOF(input) != nil {
		return wire.ErrProtocol
	}
	r, err := a.runCatalog(ctx, q)
	if err != nil {
		status := ""
		if errors.Is(err, ErrUnavailable) {
			status = wire.ErrLogDenied.Error()
		} else if errors.Is(err, history.ErrIntegrity) || errors.Is(err, history.ErrLimit) {
			// Do not disclose a scoped error after revocation. Unfiltered
			// discovery errors are sanitized without specific scope data.
			if q.Operation != "strand_list" && a.admitCatalog(ctx, q, r) != nil {
				status = wire.ErrLogDenied.Error()
			} else if errors.Is(err, history.ErrIntegrity) {
				status = wire.ErrLogIntegrity.Error()
			} else {
				status = wire.ErrLogLimit.Error()
			}
		}
		if status != "" {
			if e := wire.WriteCatalogError(output, q, status); e != nil {
				return e
			}
		}
		return err
	}
	if q.IsRepositoryCatalog() {
		if _, e := wire.RepositoryCatalogSpec(r); e != nil {
			status := wire.ErrLogIntegrity.Error()
			if errors.Is(e, history.ErrLimit) {
				status = wire.ErrLogLimit.Error()
			}
			if a.admitCatalog(ctx, q, r) != nil {
				status = wire.ErrLogDenied.Error()
			}
			if sendErr := wire.WriteCatalogError(output, q, status); sendErr != nil {
				return sendErr
			}
			return e
		}
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.admitCatalog(ctx, q, r)
	})
	return wire.SendCatalog(sender.Send, q, r)
}
