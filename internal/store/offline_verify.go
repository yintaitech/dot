package store

import (
	"context"
	"encoding/hex"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// VerifyAuthorityOffline is a trusted operator primitive, never a remotely
// authorized command. Caller must fence admission/writes before calling it.
// It validates one coherent snapshot, not external continuity, current
// organizational authorization policy, fencing, or recovery-point completeness.
func (r Reader) VerifyAuthorityOffline(ctx context.Context) error {
	return r.read(ctx, func(tx pgx.Tx) error {
		// Start from the child tables as well as existing scopes: no invisible
		// orphan row can escape merely because its parent is absent.
		checks := []struct{ name, query string }{
			{"orphan strand", `SELECT EXISTS(SELECT 1 FROM dot.strands s WHERE NOT EXISTS(SELECT 1 FROM dot.repositories p WHERE p.repository_id=s.repository_id))`},
			{"repository grant relation", `SELECT EXISTS(SELECT 1 FROM dot.repository_grants g WHERE g.role NOT IN(2,3) OR NOT EXISTS(SELECT 1 FROM dot.repositories r WHERE r.repository_id=g.repository_id) OR NOT EXISTS(SELECT 1 FROM dot.principals p WHERE p.principal_id=g.principal_id))`},
			{"repository lock guard", `SELECT EXISTS(SELECT 1 FROM dot.repositories WHERE lock_guard IS DISTINCT FROM TRUE)`},
			{"orphan repository namespace", `SELECT EXISTS(SELECT 1 FROM dot.repositories r LEFT JOIN dot.namespaces n ON n.namespace_id=r.namespace_id WHERE n.namespace_id IS NULL)`},
			{"duplicate namespace name", `SELECT EXISTS(SELECT 1 FROM dot.namespaces GROUP BY name COLLATE "C" HAVING count(*)>1)`},
			{"duplicate repository name", `SELECT EXISTS(SELECT 1 FROM dot.repositories GROUP BY namespace_id,name COLLATE "C" HAVING count(*)>1)`},
			{"duplicate strand name", `SELECT EXISTS(SELECT 1 FROM dot.strands GROUP BY repository_id,name COLLATE "C" HAVING count(*)>1)`},
			{"duplicate created strand receipt", `SELECT EXISTS(SELECT 1 FROM dot.strand_creation_receipt WHERE outcome='CREATED' GROUP BY repository_id,proposed_strand_id HAVING count(*)>1)`},
		}
		for _, table := range []string{"revisions", "assets", "asset_versions", "contents", "request_results"} {
			checks = append(checks, struct{ name, query string }{"orphan " + table, "SELECT EXISTS(SELECT 1 FROM dot." + table + " c WHERE NOT EXISTS(SELECT 1 FROM dot.strands s WHERE (s.repository_id,s.strand_id)=(c.repository_id,c.strand_id)))"})
		}
		for _, check := range checks {
			var bad bool
			if e := tx.QueryRow(ctx, check.query).Scan(&bad); e != nil {
				return e
			}
			if bad {
				return corrupt(check.name)
			}
		}
		if e := verifyOfflineCatalogNames(ctx, tx); e != nil {
			return e
		}
		if e := verifyOfflineAddReceipts(ctx, tx); e != nil {
			return e
		}
		// All outcomes, including unbound barriers and rejected rows that are
		// not reachable by following accepted revisions.
		var bad bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(
   SELECT 1 FROM dot.request_results q
   LEFT JOIN dot.revisions r ON (r.repository_id,r.strand_id,r.owner_principal_id,r.request_id)=(q.repository_id,q.strand_id,q.owner_principal_id,q.request_id)
   LEFT JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(q.repository_id,q.strand_id,q.base_seq)
   LEFT JOIN dot.principals p ON p.principal_id=q.owner_principal_id
   LEFT JOIN dot.principals a ON a.principal_id=q.decided_by
   WHERE p.principal_id IS NULL OR a.principal_id IS NULL OR
    (q.base_seq IS NOT NULL AND (b.seq IS NULL OR q.base_seq<0 OR q.base_seq>100000)) OR
    NOT COALESCE(
      (q.outcome=1 AND q.reason='ACCEPTED' AND octet_length(q.input_digest)=32 AND q.base_seq IS NOT NULL AND q.accepted_seq=q.base_seq+1 AND q.decided_by=q.owner_principal_id AND r.seq=q.accepted_seq)
      OR
      (q.outcome=2 AND q.accepted_seq IS NULL AND r.seq IS NULL AND
       ((q.reason='RESOLVED' AND q.input_digest IS NULL AND q.base_seq IS NULL)
        OR (q.reason IN ('NO_CHANGES','METADATA_ONLY','CONFLICT') AND octet_length(q.input_digest)=32 AND q.decided_by=q.owner_principal_id AND (q.reason='CONFLICT' OR q.base_seq IS NOT NULL)))),FALSE)
  )`).Scan(&bad); e != nil {
			return e
		}
		if bad {
			return corrupt("terminal relation or shape")
		}
		// Bounded keyset batches in the same read-only transaction. Release the
		// row cursor before running each complete prefix and content verification.
		var lastRepo, lastStrand pgtype.UUID
		for {
			rows, e := tx.Query(ctx, `SELECT repository_id,strand_id FROM dot.strands
   WHERE $1::uuid IS NULL OR (repository_id,strand_id)>($1::uuid,$2::uuid)
   ORDER BY repository_id,strand_id LIMIT 128`, lastRepo, lastStrand)
			if e != nil {
				return e
			}
			batch := make([]history.Scope, 0, 128)
			for rows.Next() {
				var repo, strand pgtype.UUID
				if e = rows.Scan(&repo, &strand); e != nil {
					rows.Close()
					return e
				}
				if !repo.Valid || !strand.Valid {
					rows.Close()
					return corrupt("scope identity")
				}
				batch = append(batch, history.Scope{Repository: uuid(repo), Strand: uuid(strand)})
				lastRepo, lastStrand = repo, strand
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			for _, s := range batch {
				if e = verifyScope(ctx, tx, s); e != nil {
					return e
				}
			}
			if len(batch) < 128 {
				return nil
			}
		}
	})
}

// Names use the same exact byte/path contract as the corresponding online
// creation/locator path. SQL constraints alone may not survive a bad restore.
func verifyOfflineCatalogNames(ctx context.Context, tx pgx.Tx) error {
	rows, e := tx.Query(ctx, `SELECT 'namespace',namespace_id,name FROM dot.namespaces
 UNION ALL SELECT 'repository',repository_id,name FROM dot.repositories
 UNION ALL SELECT 'strand',strand_id,name FROM dot.strands`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		var id pgtype.UUID
		if e = rows.Scan(&kind, &id, &name); e != nil {
			return e
		}
		valid := history.ValidRepositoryComponent(name)
		if kind == "strand" {
			valid = history.ValidStrandName(name)
		}
		if !id.Valid || uuid(id) == (history.UUID{}) || !valid {
			return corrupt("catalog identity or name")
		}
	}
	return rows.Err()
}

// Original binding is historical: a legitimate controlled-loss restore can
// contain internally valid receipts from the retired lineage. Reconstruct
// the original query, not the current serving authority, and verify the
// exact persisted digest and immutable receipt structure in this snapshot.
// This is internal integrity, never proof of external lineage continuity.
func verifyOfflineAddReceipts(ctx context.Context, tx pgx.Tx) error {
	rows, e := tx.Query(ctx, `SELECT c.repository_id::text,c.owner_principal_id::text,c.request_id::text,c.proposed_strand_id::text,
 c.original_authority_binding,c.name,c.request_digest,c.outcome,c.genesis_revision_id::text,c.rejected_reason,
 (r.repository_id IS NOT NULL),(p.principal_id IS NOT NULL),s.name,g.seq,
 EXISTS(SELECT 1 FROM dot.strands n WHERE n.repository_id=c.repository_id AND n.name COLLATE "C"=c.name COLLATE "C")
 FROM dot.strand_creation_receipt c
 LEFT JOIN dot.repositories r ON r.repository_id=c.repository_id
 LEFT JOIN dot.principals p ON p.principal_id=c.owner_principal_id
 LEFT JOIN dot.strands s ON (s.repository_id,s.strand_id)=(c.repository_id,c.proposed_strand_id)
 LEFT JOIN dot.revisions g ON (g.repository_id,g.strand_id,g.revision_id)=(c.repository_id,c.proposed_strand_id,c.genesis_revision_id)`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var q wire.AddRequest
		var receipt wire.AddReceipt
		var digest []byte
		var genesis, reason, actualName pgtype.Text
		var seq pgtype.Int8
		var repoOK, ownerOK, nameConflict bool
		if e = rows.Scan(&q.Repository, &q.Owner, &q.Request, &q.Strand, &q.Original, &q.Name, &digest, &receipt.Outcome, &genesis, &reason, &repoOK, &ownerOK, &actualName, &seq, &nameConflict); e != nil {
			return e
		}
		authority, activation, _, ok := wire.BindingParts(q.Original)
		if !ok || !repoOK || !ownerOK || len(digest) != 32 {
			return corrupt("Add receipt identity")
		}
		q.Operation = "strand_add_v1"
		q.AuthorityID = authority
		q.ActivationID = activation
		receipt.Query = q
		receipt.Digest = hex.EncodeToString(digest)
		if genesis.Valid {
			receipt.Genesis = genesis.String
		}
		if reason.Valid {
			receipt.Reason = reason.String
		}
		if !receipt.Valid(q) {
			return corrupt("Add receipt binding or terminal shape")
		}
		switch receipt.Outcome {
		case "CREATED":
			if !genesis.Valid || reason.Valid || !actualName.Valid || actualName.String != q.Name || !seq.Valid || seq.Int64 != 0 {
				return corrupt("Add receipt exact Genesis")
			}
		case "REJECTED":
			if genesis.Valid || !reason.Valid || (receipt.Reason == "NAME_CONFLICT" && !nameConflict) || (receipt.Reason == "STRAND_ID_CONFLICT" && !actualName.Valid) {
				return corrupt("Add rejected receipt relation")
			}
		}
	}
	return rows.Err()
}
