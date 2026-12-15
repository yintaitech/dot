package store

import (
	"context"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// A complete authorized catalog, including an empty repository. Parent lock
// excludes creation/ACL mutations during membership capture. Individual pins
// are captured under normal Strand locks; no global Revision is introduced.
func (a Authority) repositoryCatalog(ctx context.Context, q wire.CatalogRequest) (*wire.CatalogRepository, []wire.CatalogStrand, error) {
	tx, err := beginAuthority(ctx, a.Conn)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	var repo history.UUID
	if q.RepositoryID != "" {
		repo, err = history.ParseUUID(q.RepositoryID)
		if err != nil {
			return nil, nil, ErrInvalidInput
		}
	} else {
		rows, e := tx.Query(ctx, `SELECT r.repository_id FROM dot.repositories r JOIN dot.repository_grants g USING(repository_id)
 WHERE r.name COLLATE "C"=$1 AND g.principal_id=$2 AND g.role IN(2,3) LIMIT 2`, q.Name, sqlID(a.Actor.Principal))
		if e != nil {
			return nil, nil, e
		}
		n := 0
		for rows.Next() {
			var id pgtype.UUID
			if e = rows.Scan(&id); e != nil || !id.Valid {
				rows.Close()
				return nil, nil, history.ErrIntegrity
			}
			repo = uuid(id)
			n++
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, nil, e
		}
		if n != 1 {
			return nil, nil, ErrUnavailable
		}
	}
	if err = lockRepository(ctx, tx, repo, false); err != nil {
		return nil, nil, err
	}
	role, err := repositoryRole(ctx, tx, repo, a.Actor)
	if err != nil {
		return nil, nil, err
	}
	if role < Operator {
		return nil, nil, ErrUnavailable
	}
	var name string
	if err = tx.QueryRow(ctx, "SELECT name FROM dot.repositories WHERE repository_id=$1", sqlID(repo)).Scan(&name); err != nil {
		return nil, nil, err
	}
	if q.Name != "" {
		// Recheck exact authorized label resolution after parent lock.
		var count int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM dot.repositories r JOIN dot.repository_grants g USING(repository_id) WHERE r.name COLLATE "C"=$1 AND g.principal_id=$2 AND g.role IN(2,3)`, q.Name, sqlID(a.Actor.Principal)).Scan(&count); err != nil {
			return nil, nil, err
		}
		if count != 1 || name != q.Name {
			return nil, nil, ErrUnavailable
		}
	}
	ids, err := tx.Query(ctx, "SELECT strand_id FROM dot.strands WHERE repository_id=$1 ORDER BY strand_id LIMIT $2", sqlID(repo), wire.MaxCatalogRows+1)
	if err != nil {
		return nil, nil, err
	}
	scopes := []history.Scope{}
	for ids.Next() {
		var id pgtype.UUID
		if err = ids.Scan(&id); err != nil || !id.Valid {
			ids.Close()
			return nil, nil, history.ErrIntegrity
		}
		scopes = append(scopes, history.Scope{Repository: repo, Strand: uuid(id)})
	}
	err = ids.Err()
	ids.Close()
	if err != nil {
		return nil, nil, err
	}
	if len(scopes) > wire.MaxCatalogRows {
		return nil, nil, history.ErrLimit
	}
	out := make([]wire.CatalogStrand, 0, len(scopes))
	for _, s := range scopes {
		if err = lockStrand(ctx, tx, s, false); err != nil {
			return nil, nil, err
		}
		p, e := head(ctx, tx, s)
		if e != nil {
			return nil, nil, e
		}
		row, e := catalogStrand(ctx, tx, s, p, role)
		if e != nil {
			return nil, nil, e
		}
		out = append(out, row)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return &wire.CatalogRepository{RepositoryID: wireUUID(repo), Name: name, Role: roleText(role)}, out, nil
}
