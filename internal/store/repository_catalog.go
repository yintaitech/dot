package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// catalogCommitMessage extracts the validated message from canonical metadata.
func catalogCommitMessage(metadata []byte, sequence int64) (string, error) {
	if sequence == 0 {
		if metadata != nil {
			return "", history.ErrIntegrity
		}
		return "", nil
	}
	if validateMetadata(metadata, true) != nil {
		return "", history.ErrIntegrity
	}
	d := decoder{b: metadata}
	d.tag("DOT-COMMIT-METADATA-V1")
	message := d.field(4096)
	if d.err != nil {
		return "", history.ErrIntegrity
	}
	return string(message), nil
}

// A complete authorized catalog, including an empty repository. Parent lock
// excludes creation/ACL mutations during membership capture. Individual pins
// are captured under normal Strand locks; no global Revision is introduced.
func (a Authority) repositoryCatalog(ctx context.Context, q wire.CatalogRequest) (*wire.CatalogRepository, []wire.CatalogStrand, error) {
	defer e4metrics.Start("repository_catalog_capture").Done()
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
		namespace, name, ok := history.SplitRepositoryName(q.Name)
		if !ok {
			return nil, nil, ErrInvalidInput
		}
		rows, e := tx.Query(ctx, `SELECT r.repository_id FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) JOIN dot.repository_grants g USING(repository_id)
 WHERE n.name=$1 AND r.name=$2 AND g.principal_id=$3 AND g.role IN(2,3) LIMIT 2`, namespace, name, sqlID(a.Actor.Principal))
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
	var nameText pgtype.Text
	if err = tx.QueryRow(ctx, "SELECT CASE WHEN octet_length(n.name||'/'||r.name)<=$2 THEN n.name||'/'||r.name ELSE NULL END FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) WHERE repository_id=$1", sqlID(repo), history.MaxCatalogLabelBytes).Scan(&nameText); err != nil {
		return nil, nil, err
	}
	if !nameText.Valid {
		return &wire.CatalogRepository{RepositoryID: wireUUID(repo), Role: roleText(role)}, nil, history.ErrLimit
	}
	name := nameText.String
	if q.Name != "" {
		// Recheck exact authorized label resolution after parent lock.
		var count int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) JOIN dot.repository_grants g USING(repository_id) WHERE n.name||'/'||r.name=$1 AND g.principal_id=$2 AND g.role IN(2,3)`, q.Name, sqlID(a.Actor.Principal)).Scan(&count); err != nil {
			return nil, nil, err
		}
		if count != 1 || name != q.Name {
			return nil, nil, ErrUnavailable
		}
	}
	// One statement's MVCC snapshot binds each membership row to its exact head.
	// Parent authorization remains locked; concurrent Strand commits need no
	// artificial repository-wide revision or retained per-member locks.
	header := &wire.CatalogRepository{RepositoryID: wireUUID(repo), Name: name, Role: roleText(role)}
	e4metrics.Count("repository_catalog_member_statements", 1)
	metadataProjection := q.Operation == wire.RepositoryCatalogMetadataOperation
	columns := "s.strand_id,CASE WHEN octet_length(s.name)<=$3 THEN s.name ELSE NULL END,s.head_seq,r.revision_id"
	if metadataProjection {
		// Bound metadata in PostgreSQL before any bytes reach the Go process.
		columns += ",r.change_digest,CASE WHEN octet_length(r.metadata)<=36928 THEN r.metadata ELSE NULL END,octet_length(r.metadata),r.accepted_at"
	}
	rows, err := tx.Query(ctx, `SELECT `+columns+`
 FROM dot.strands s LEFT JOIN dot.revisions r
 ON (r.repository_id,r.strand_id,r.seq)=(s.repository_id,s.strand_id,s.head_seq)
 WHERE s.repository_id=$1 ORDER BY s.strand_id LIMIT $2`, sqlID(repo), wire.MaxRepositoryCatalogRows+1, history.MaxStrandNameBytes)
	if err != nil {
		return header, nil, err
	}
	defer rows.Close()
	out := []wire.CatalogStrand{}
	// Refuse an unencodable catalogue while collecting the set, before
	// accumulating more than the bounded canonical response payload.
	encoded := 0
	names := map[string]bool{}
	for rows.Next() {
		e4metrics.Count("repository_catalog_rows", 1)
		if len(out) == wire.MaxRepositoryCatalogRows {
			return header, nil, history.ErrLimit
		}
		var sid, rid pgtype.UUID
		var strandName pgtype.Text
		var seq int64
		var changeDigest, metadata []byte
		var metadataLength pgtype.Int4
		var acceptedAt pgtype.Timestamptz
		if metadataProjection {
			err = rows.Scan(&sid, &strandName, &seq, &rid, &changeDigest, &metadata, &metadataLength, &acceptedAt)
		} else {
			err = rows.Scan(&sid, &strandName, &seq, &rid)
		}
		if err != nil {
			return header, nil, err
		}
		if !strandName.Valid || !history.ValidStrandName(strandName.String) || names[strandName.String] {
			return header, nil, history.ErrIntegrity
		}
		names[strandName.String] = true
		if !sid.Valid || !rid.Valid || seq < 0 || seq > history.MaxRevisions {
			return header, nil, history.ErrIntegrity
		}
		row := wire.CatalogStrand{RepositoryID: header.RepositoryID, RepositoryName: header.Name, StrandID: wireUUID(uuid(sid)), Name: strandName.String, RevisionID: wireUUID(uuid(rid)), Sequence: strconv.FormatInt(seq, 10), Role: header.Role}
		if metadataProjection {
			if metadataLength.Valid && (metadataLength.Int32 > 36928 || int(metadataLength.Int32) != len(metadata) || metadata == nil) {
				return header, nil, history.ErrIntegrity
			}
			message, e := catalogCommitMessage(metadata, seq)
			if e != nil || len(changeDigest) != 32 || !acceptedAt.Valid || acceptedAt.InfinityModifier != pgtype.Finite || acceptedAt.Time.IsZero() {
				return header, nil, history.ErrIntegrity
			}
			row.Commitment = hex.EncodeToString(changeDigest)
			row.Message = message
			row.CommittedAt = acceptedAt.Time.UTC().Format(time.RFC3339Nano)
		}
		raw, e := json.Marshal(row)
		if e != nil {
			return header, nil, e
		}
		if len(raw)+1 > wire.MaxSpool-encoded {
			return header, nil, history.ErrLimit
		}
		encoded += len(raw) + 1
		out = append(out, row)
	}
	if err = rows.Err(); err != nil {
		return header, nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return header, out, nil
}
