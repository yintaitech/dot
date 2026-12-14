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

// Fault injection only in the disposable, network-isolated PG CI fixture.
// Runtime reads use the nonowner role. Privileged fixture damage is restored
// after each subtest; no production maintenance or repair API is implied.
func TestPostgresReviewRegressions(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err = conn.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
		t.Fatal(err)
	}
	r := Reader{Conn: conn}
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	other := history.Scope{Repository: fixtureID(80), Strand: fixtureID(88)}
	p6 := Pin{fixtureID(60), 6}
	p7 := Pin{fixtureID(70), 7}
	exec := func(t *testing.T, q string, args ...any) {
		t.Helper()
		if _, e := admin.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	integrity := func(t *testing.T, e error) {
		t.Helper()
		if !errors.Is(e, history.ErrIntegrity) {
			t.Fatalf("expected INTEGRITY_ERROR, got %v", e)
		}
	}

	t.Run("P1-01 missing repository", func(t *testing.T) {
		if e := r.Verify(ctx, other); e != nil {
			t.Fatal(e)
		}
		exec(t, "CREATE TEMP TABLE e1_repo_restore AS SELECT * FROM dot.repositories WHERE repository_id=$1", sqlID(other.Repository))
		t.Cleanup(func() { exec(t, "DROP TABLE e1_repo_restore") })
		// Bypass FK triggers ONLY in this isolated admin fault transaction.
		tx, e := admin.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		if _, e = tx.Exec(ctx, "SET LOCAL session_replication_role = replica"); e != nil {
			t.Fatal(e)
		}
		tag, e := tx.Exec(ctx, "DELETE FROM dot.repositories WHERE repository_id=$1", sqlID(other.Repository))
		if e != nil || tag.RowsAffected() != 1 {
			t.Fatal("fault not injected", tag, e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			exec(t, "INSERT INTO dot.repositories SELECT * FROM e1_repo_restore")
			if e := r.Verify(ctx, other); e != nil {
				t.Fatal("restored repository", e)
			}
		})
		// The restore table must survive until cleanup runs.
		var count int
		if e = admin.QueryRow(ctx, "SELECT count(*) FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", sqlID(other.Repository), sqlID(other.Strand)).Scan(&count); e != nil || count != 1 {
			t.Fatal("orphan Strand not retained", count, e)
		}
		integrity(t, r.Verify(ctx, other))
		if m, e := r.Snapshot(ctx, other, Pin{fixtureID(90), 1}); m != nil {
			t.Fatal("orphan snapshot returned", m)
		} else {
			integrity(t, e)
		}
		if e := r.Verify(ctx, s); e != nil {
			t.Fatal("unrelated repository affected", e)
		}
	})

	t.Run("P2-01 head rollback with retained suffix", func(t *testing.T) {
		fixed, e := r.ResolveRevision(ctx, s, p7.ID)
		if e != nil || fixed != p7 {
			t.Fatal(fixed, e)
		}
		exec(t, "UPDATE dot.strands SET head_seq=6 WHERE repository_id=$1 AND strand_id=$2", sqlID(s.Repository), sqlID(s.Strand))
		t.Cleanup(func() {
			exec(t, "UPDATE dot.strands SET head_seq=7 WHERE repository_id=$1 AND strand_id=$2", sqlID(s.Repository), sqlID(s.Strand))
		})
		_, e = r.Snapshot(ctx, s, fixed)
		integrity(t, e)
		_, e = r.Log(ctx, s, fixed, nil)
		integrity(t, e)
		_, e = r.ResolveRevision(ctx, s, fixed.ID)
		integrity(t, e)
		integrity(t, r.Verify(ctx, s))
		_, e = r.Snapshot(ctx, s, p6)
		integrity(t, e)
	})

	t.Run("P2-02 exact early prefix independent of later damage", func(t *testing.T) {
		empty := []byte{}
		exact := binding.Metadata([]byte("  fixture R7  "), &empty)
		exec(t, "UPDATE dot.revisions SET metadata=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=7", []byte("tampered later metadata"), sqlID(s.Repository), sqlID(s.Strand))
		t.Cleanup(func() {
			exec(t, "UPDATE dot.revisions SET metadata=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=7", exact, sqlID(s.Repository), sqlID(s.Strand))
		})
		fixed, e := r.ResolveRevision(ctx, s, p6.ID)
		if e != nil || fixed != p6 {
			t.Fatal("early exact revision", fixed, e)
		}
		log, e := r.Log(ctx, s, fixed, nil)
		if e != nil || len(log.Entries) != 6 || log.Entries[0].RevisionID != p6.ID {
			t.Fatal("early log", log, e)
		}
		if _, b, e := r.ReadPath(ctx, s, fixed, "facts.md"); e != nil || string(b) != "hello\n" {
			t.Fatal("early bytes", b, e)
		}
		_, e = r.ResolveRevision(ctx, s, p7.ID)
		integrity(t, e)
		_, e = r.ResolveRevision(ctx, s, fixtureID(99))
		integrity(t, e)
		_, e = r.ReadAsset(ctx, s, fixtureID(8))
		integrity(t, e)
		_, _, e = r.ReadVersion(ctx, s, fixtureID(9))
		integrity(t, e)
		_, e = r.ReadTransaction(ctx, s, fixtureID(7))
		integrity(t, e)
		integrity(t, r.Verify(ctx, s))
	})

	t.Run("healthy unknown and wrong scope remain unavailable", func(t *testing.T) {
		for _, id := range []history.UUID{fixtureID(99), fixtureID(90)} {
			if _, e := r.ResolveRevision(ctx, s, id); !errors.Is(e, ErrUnavailable) {
				t.Fatal("unknown/cross-scope", e)
			}
		}
		if _, e := r.Snapshot(ctx, s, Pin{fixtureID(99), 8}); !errors.Is(e, ErrUnavailable) {
			t.Fatal("unknown future pin", e)
		}
		if e := r.Verify(ctx, s); e != nil {
			t.Fatal("fixture not restored", e)
		}
	})
}
