package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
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
			{"repository admin relation", `SELECT EXISTS(SELECT 1 FROM dot.repository_admins a WHERE NOT EXISTS(SELECT 1 FROM dot.repositories p WHERE p.repository_id=a.repository_id) OR NOT EXISTS(SELECT 1 FROM dot.principals p WHERE p.principal_id=a.principal_id))`},
			{"strand grant relation", `SELECT EXISTS(SELECT 1 FROM dot.strand_grants g WHERE g.role NOT IN(1,2,3) OR NOT EXISTS(SELECT 1 FROM dot.strands s WHERE (s.repository_id,s.strand_id)=(g.repository_id,g.strand_id)) OR NOT EXISTS(SELECT 1 FROM dot.principals p WHERE p.principal_id=g.principal_id))`},
			{"repository lock guard", `SELECT EXISTS(SELECT 1 FROM dot.repositories WHERE lock_guard IS DISTINCT FROM TRUE)`},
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
