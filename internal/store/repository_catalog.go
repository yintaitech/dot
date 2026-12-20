package store

import (
	"bytes"
	"context"
	"encoding/binary"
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
	if ValidateCommitMetadata(metadata, true) != nil {
		return "", history.ErrIntegrity
	}
	prefix := []byte("DOT-COMMIT-METADATA-V1\\x00")
	if !bytes.HasPrefix(metadata, prefix) {
		return "", history.ErrIntegrity
	}
	off := len(prefix)
	if len(metadata)-off < 8 {
		return "", history.ErrIntegrity
	}
	n := binary.BigEndian.Uint64(metadata[off : off+8])
	off += 8
	if n > 4096 || n > uint64(len(metadata)-off) {
		return "", history.ErrIntegrity
	}
	message := metadata[off : off+int(n)]
	off += int(n)
	if off >= len(metadata) {
		return "", history.ErrIntegrity
	}
	flag := metadata[off]
	off++
	switch flag {
	case 0:
		if off != len(metadata) {
			return "", history.ErrIntegrity
		}
	case 1:
		if len(metadata)-off < 8 {
			return "", history.ErrIntegrity
		}
		length := binary.BigEndian.Uint64(metadata[off : off+8])
		off += 8
		if length > 32768 || length != uint64(len(metadata)-off) {
			return "", history.ErrIntegrity
		}
		off += int(length)
	default:
		return "", history.ErrIntegrity
	}
	if off != len(metadata) {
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
	rows, err := tx.Query(ctx, `SELECT s.strand_id,CASE WHEN octet_length(s.name)<=$3 THEN s.name ELSE NULL END,s.head_seq,r.revision_id,r.change_digest,r.metadata,r.accepted_at
 FROM dot.strands s JOIN dot.revisions r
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
		var acceptedAt time.Time
		if err = rows.Scan(&sid, &strandName, &seq, &rid, &changeDigest, &metadata, &acceptedAt); err != nil {
			return header, nil, err
		}
		if !strandName.Valid || !history.ValidStrandName(strandName.String) || names[strandName.String] {
			return header, nil, history.ErrIntegrity
		}
		names[strandName.String] = true
		if !sid.Valid || !rid.Valid || seq < 0 || seq > history.MaxRevisions {
			return header, nil, history.ErrIntegrity
		}
		message, e := catalogCommitMessage(metadata, seq)
		if e != nil || len(changeDigest) != 32 || acceptedAt.IsZero() {
			return header, nil, history.ErrIntegrity
		}
		row := wire.CatalogStrand{RepositoryID: header.RepositoryID, RepositoryName: header.Name, StrandID: wireUUID(uuid(sid)), Name: strandName.String, RevisionID: wireUUID(uuid(rid)), Sequence: strconv.FormatInt(seq, 10), Role: header.Role, Commitment: hex.EncodeToString(changeDigest), Message: message, CommittedAt: acceptedAt.UTC().Format(time.RFC3339Nano)}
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
