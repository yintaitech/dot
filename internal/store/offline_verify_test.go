package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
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
		inject(t, "INSERT INTO dot.strand_grants VALUES($1,$2,$3,2)", append(scopeArgs(s), sqlID(ghost))...)
		t.Cleanup(func() {
			exec(t, "DELETE FROM dot.strand_grants WHERE repository_id=$1 AND strand_id=$2 AND principal_id=$3", append(scopeArgs(s), sqlID(ghost))...)
			healthy(t)
		})
		fail(t)
	})
	t.Run("orphan repository admin", func(t *testing.T) {
		ghost := fixtureID(176)
		inject(t, "INSERT INTO dot.repository_admins VALUES($1,$2)", sqlID(s.Repository), sqlID(ghost))
		t.Cleanup(func() {
			exec(t, "DELETE FROM dot.repository_admins WHERE repository_id=$1 AND principal_id=$2", sqlID(s.Repository), sqlID(ghost))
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
