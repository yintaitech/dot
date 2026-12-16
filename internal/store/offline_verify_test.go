package store

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestPostgresOfflineIntegrity(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := fixtureRuntime(t, ctx)
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	reader := Reader{Conn: c}
	s, g := recoveryFixture(t, ctx, c, 171)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: c, Actor: owner}
	key := fixtureID(173)
	if _, e = a.Resolve(ctx, s, owner.Principal, key); e != nil {
		t.Fatal(e)
	}
	healthy := func(t *testing.T) {
		t.Helper()
		if e := reader.VerifyAuthorityOffline(ctx); e != nil {
			t.Fatal("healthy authority", e)
		}
	}
	healthy(t)
	exec := func(t *testing.T, q string, args ...any) {
		t.Helper()
		if _, e := admin.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	// A test-only transaction bypasses FK triggers. The healthy scope remains
	// readable, but an offline global verification must discover the orphan.
	inject := func(t *testing.T, q string, args ...any) {
		t.Helper()
		tx, e := admin.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		if _, e = tx.Exec(ctx, "SET LOCAL session_replication_role=replica"); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
	}
	fail := func(t *testing.T) {
		t.Helper()
		if e := reader.VerifyAuthorityOffline(ctx); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("global corruption missed", e)
		}
	}
	t.Run("reverse orphan content", func(t *testing.T) {
		ghost := history.Scope{Repository: s.Repository, Strand: fixtureID(174)}
		d := binding.Hash([]byte("orphan"))
		inject(t, "INSERT INTO dot.contents VALUES($1,$2,$3,6,$4)", append(scopeArgs(ghost), d[:], []byte("orphan"))...)
		t.Cleanup(func() {
			exec(t, "DELETE FROM dot.contents WHERE repository_id=$1 AND strand_id=$2", scopeArgs(ghost)...)
			healthy(t)
		})
		if e := reader.Verify(ctx, s); e != nil {
			t.Fatal("healthy unrelated scope", e)
		}
		fail(t)
	})
	t.Run("orphan grant principal", func(t *testing.T) {
		ghost := fixtureID(175)
		inject(t, "INSERT INTO dot.repository_grants VALUES($1,$2,2)", sqlID(s.Repository), sqlID(ghost))
		t.Cleanup(func() {
			exec(t, "DELETE FROM dot.repository_grants WHERE repository_id=$1 AND principal_id=$2", sqlID(s.Repository), sqlID(ghost))
			healthy(t)
		})
		fail(t)
	})
	t.Run("orphan repository admin", func(t *testing.T) {
		ghost := fixtureID(176)
		inject(t, "INSERT INTO dot.repository_grants VALUES($1,$2,3)", sqlID(s.Repository), sqlID(ghost))
		t.Cleanup(func() {
			exec(t, "DELETE FROM dot.repository_grants WHERE repository_id=$1 AND principal_id=$2", sqlID(s.Repository), sqlID(ghost))
			healthy(t)
		})
		fail(t)
	})
	t.Run("corrupt rejected terminal reason", func(t *testing.T) {
		args := append(scopeArgs(s), sqlID(owner.Principal), sqlID(key))
		// Retain valid SQL constraints but change an unbound barrier into a
		// fabricated bound reason.
		digest := binding.Hash(nil)
		exec(t, "UPDATE dot.request_results SET reason='FABRICATED',input_digest=$5 WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", append(args, digest[:])...)
		t.Cleanup(func() {
			exec(t, "UPDATE dot.request_results SET reason='RESOLVED',input_digest=NULL WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", args...)
			healthy(t)
		})
		fail(t)
		if _, e = a.Result(ctx, s, owner.Principal, key); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("invalid result", e)
		}
		if _, e = a.Resolve(ctx, s, owner.Principal, key); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("invalid resolve", e)
		}
	})
	t.Run("accepted terminal reason corruption", func(t *testing.T) {
		data := []byte("verified")
		c := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
		k := fixtureID(177)
		m := binding.Metadata([]byte("verify"), nil)
		raw, d := commitFixture(s, owner.Principal, k, g, nil, []InputChange{{Path: "x", Operation: 1, New: &c}}, m)
		out, e := a.Commit(ctx, s, raw, m, d, map[binding.Digest][]byte{c.Digest: data})
		if e != nil || out.Status != "ACCEPTED" {
			t.Fatal(out, e)
		}
		args := append(scopeArgs(s), sqlID(owner.Principal), sqlID(k))
		exec(t, "UPDATE dot.request_results SET reason='FABRICATED' WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", args...)
		t.Cleanup(func() {
			exec(t, "UPDATE dot.request_results SET reason='ACCEPTED' WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", args...)
			healthy(t)
		})
		fail(t)
		if e = reader.Verify(ctx, s); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("accepted reason ignored", e)
		}
		if _, e = a.Result(ctx, s, owner.Principal, k); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("result ignored", e)
		}
	})
}

// Real disposable SQL faults preserve valid lengths and ordinary shape
// wherever possible; the read-only verifier may neither accept nor repair.
func TestPostgresOfflineAddReceiptsAndCatalog(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	bootstrap, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer bootstrap.Close(ctx)
	if _, e = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	c := fixtureRuntime(t, ctx)
	reader := Reader{Conn: c}
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: c, Actor: owner}
	repo, e := BootstrapRepository(ctx, bootstrap, "fixture/offline-add-integrity", owner.Principal)
	if e != nil {
		t.Fatal(e)
	}
	newID := func() string {
		v, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		return wireUUID(v)
	}
	q := wire.AddRequest{Operation: "strand_add_v1", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", Repository: wireUUID(repo), Strand: newID(), Owner: wireUUID(owner.Principal), Request: newID(), Name: "customer"}
	q.Original = "v1:" + q.AuthorityID + ":" + q.ActivationID + ":" + strings.Repeat("a", 64)
	created, e := a.AddStrand(ctx, q)
	if e != nil || created.Outcome != "CREATED" {
		t.Fatal(created, e)
	}
	rejectedQ := q
	rejectedQ.Strand = newID()
	rejectedQ.Request = newID()
	rejected, e := a.AddStrand(ctx, rejectedQ)
	if e != nil || rejected.Outcome != "REJECTED" {
		t.Fatal(rejected, e)
	}
	sid, _ := history.ParseUUID(q.Strand)
	gid, _ := history.ParseUUID(created.Genesis)
	scope := history.Scope{Repository: repo, Strand: sid}
	data := []byte("offline Add later revision")
	content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	commitKey, _ := history.ParseUUID(newID())
	meta := binding.Metadata([]byte("later"), nil)
	raw, d := commitFixture(scope, owner.Principal, commitKey, Pin{ID: gid, Sequence: 0}, nil, []InputChange{{Path: "x", Operation: 1, New: &content}}, meta)
	if got, e := a.Commit(ctx, scope, raw, meta, d, map[binding.Digest][]byte{content.Digest: data}); e != nil || got.Status != "ACCEPTED" {
		t.Fatal(got, e)
	}
	var later string
	if e = admin.QueryRow(ctx, "SELECT revision_id::text FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=1", scopeArgs(scope)...).Scan(&later); e != nil {
		t.Fatal(e)
	}
	healthy := func(t *testing.T) {
		t.Helper()
		if e := reader.VerifyAuthorityOffline(ctx); e != nil {
			t.Fatal("healthy", e)
		}
	}
	execute := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, e := admin.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(t *testing.T) {
		t.Helper()
		if e := reader.VerifyAuthorityOffline(ctx); !errors.Is(e, history.ErrIntegrity) {
			t.Fatal("offline corruption not rejected", e)
		}
	}
	originalDigest, _ := hex.DecodeString(q.Digest())
	rejectDigest, _ := hex.DecodeString(rejectedQ.Digest())
	healthy(t)
	where := " WHERE repository_id=$1 AND owner_principal_id=$2 AND request_id=$3"
	args := []any{q.Repository, q.Owner, q.Request}
	rejectedArgs := []any{rejectedQ.Repository, rejectedQ.Owner, rejectedQ.Request}
	t.Run("same-length CREATED digest", func(t *testing.T) {
		bad := bytes.Repeat([]byte{0xA7}, 32)
		execute(t, "UPDATE dot.strand_creation_receipt SET request_digest=$4"+where, append(args, bad)...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET request_digest=$4"+where, append(args, originalDigest)...)
			healthy(t)
		})
		reject(t)
		var observed []byte
		if e = admin.QueryRow(ctx, "SELECT request_digest FROM dot.strand_creation_receipt"+where, args...).Scan(&observed); e != nil || !bytes.Equal(observed, bad) {
			t.Fatal("verifier modified row", e)
		}
	})
	t.Run("same-length REJECTED digest", func(t *testing.T) {
		execute(t, "UPDATE dot.strand_creation_receipt SET request_digest=$4"+where, append(rejectedArgs, bytes.Repeat([]byte{0xA8}, 32))...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET request_digest=$4"+where, append(rejectedArgs, rejectDigest)...)
			healthy(t)
		})
		reject(t)
	})
	t.Run("invalid original binding even with matching digest", func(t *testing.T) {
		bad := q
		bad.Original = "invalid-binding"
		sum, _ := hex.DecodeString(bad.Digest())
		execute(t, "UPDATE dot.strand_creation_receipt SET original_authority_binding=$4,request_digest=$5"+where, append(args, bad.Original, sum)...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET original_authority_binding=$4,request_digest=$5"+where, append(args, q.Original, originalDigest)...)
			healthy(t)
		})
		reject(t)
	})
	t.Run("created receipt name with matching digest", func(t *testing.T) {
		bad := q
		bad.Name = "other-name"
		sum, _ := hex.DecodeString(bad.Digest())
		execute(t, "UPDATE dot.strand_creation_receipt SET name=$4,request_digest=$5"+where, append(args, bad.Name, sum)...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET name=$4,request_digest=$5"+where, append(args, q.Name, originalDigest)...)
			healthy(t)
		})
		reject(t)
	})
	t.Run("valid foreign key points to non-genesis revision", func(t *testing.T) {
		execute(t, "UPDATE dot.strand_creation_receipt SET genesis_revision_id=$4"+where, append(args, later)...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET genesis_revision_id=$4"+where, append(args, created.Genesis)...)
			healthy(t)
		})
		reject(t)
	})
	t.Run("valid rejected reason but no matching conflict", func(t *testing.T) {
		execute(t, "UPDATE dot.strand_creation_receipt SET rejected_reason='STRAND_ID_CONFLICT'"+where, rejectedArgs...)
		t.Cleanup(func() {
			execute(t, "UPDATE dot.strand_creation_receipt SET rejected_reason='NAME_CONFLICT'"+where, rejectedArgs...)
			healthy(t)
		})
		reject(t)
	})
	t.Run("orphan repository namespace", func(t *testing.T) {
		var ns string
		if e = admin.QueryRow(ctx, "SELECT namespace_id::text FROM dot.repositories WHERE repository_id=$1", q.Repository).Scan(&ns); e != nil {
			t.Fatal(e)
		}
		tx, e := admin.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		if _, e = tx.Exec(ctx, "SET LOCAL session_replication_role=replica"); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec(ctx, "UPDATE dot.repositories SET namespace_id=$2 WHERE repository_id=$1", q.Repository, newID()); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			execute(t, "UPDATE dot.repositories SET namespace_id=$2 WHERE repository_id=$1", q.Repository, ns)
			healthy(t)
		})
		reject(t)
	})
}
