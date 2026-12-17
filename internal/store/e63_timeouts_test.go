package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestPostgresE63EffectiveAuthorityTimeouts(t *testing.T) {
	if os.Getenv("DOT_E6_RESOURCE_BOUNDARIES") != "1" || os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("explicit disposable E6 resources PG profile")
	}
	ctx, stop := context.WithTimeout(context.Background(), 75*time.Second)
	defer stop()
	c := fixtureRuntime(t, ctx)
	owner := fixtureID(3)
	auth := Authority{Conn: c, Actor: Actor{Principal: owner}}
	scope, genesis, err := auth.CreateStrand(ctx, fixtureID(1), "e63-lock-timeout")
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	blocker, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if err := lockStrand(ctx, blocker, scope, true); err != nil {
		t.Fatal(err)
	}
	tx, err := beginAuthority(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var effective bool
	if err := tx.QueryRow(ctx, "SELECT current_setting('lock_timeout')::interval=interval '30s' AND current_setting('statement_timeout')::interval=interval '300s' AND current_setting('synchronous_commit')='on'").Scan(&effective); err != nil || !effective {
		t.Fatal("actual PostgreSQL transaction settings did not match L21", effective, err)
	}
	start := time.Now()
	err = lockStrand(ctx, tx, scope, true)
	elapsed := time.Since(start)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "55P03" || elapsed < 29*time.Second || elapsed > 45*time.Second {
		t.Fatal("expected native 30s row-lock timeout", err, elapsed)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// Same blocked operation through real write admission, with a shorter
	// caller deadline; lookup the original key independently afterward.
	key, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	bytes := []byte("not accepted while lock is held")
	meta := binding.Metadata([]byte("e6 deadline"), nil)
	content := history.Content{Digest: binding.Hash(bytes), Length: uint64(len(bytes))}
	desc, h := commitFixture(scope, owner, key, genesis, nil, []InputChange{{Path: "blocked.bin", Operation: 1, New: &content}}, meta)
	deadline, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	outcome, err := auth.Commit(deadline, scope, desc, meta, h, map[binding.Digest][]byte{content.Digest: bytes})
	cancel()
	if !errors.Is(err, ErrUnknown) || outcome.Status != "" {
		t.Fatal("timeout fabricated a terminal", outcome, err)
	}
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	fresh := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: owner}}
	result, err := fresh.Result(ctx, scope, owner, key)
	if err != nil || result.Status != "UNKNOWN" {
		t.Fatal(result, err)
	}
	var unchanged bool
	if err := db.QueryRow(ctx, `SELECT
 (SELECT head_seq=0 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2) AND
 (SELECT count(*)=1 FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2) AND
 NOT EXISTS(SELECT 1 FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2) AND
 NOT EXISTS(SELECT 1 FROM dot.assets WHERE repository_id=$1 AND strand_id=$2) AND
 NOT EXISTS(SELECT 1 FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2) AND
 NOT EXISTS(SELECT 1 FROM dot.contents WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(scope)...).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("failed lock changed authority state", unchanged, err)
	}
	t.Logf("E6_L21_PG_TIMEOUTS complete lock=30s lock_actual=%v statement_effective=300s synchronous_commit=on unknown_preserved=true no_sql_delta=true", elapsed)
}
