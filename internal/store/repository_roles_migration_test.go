package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

// Disposable CI PG only. A separate temporary database runs the actual
// migrations; never remove an old grant from a user's database.
func TestPostgresRepositoryRoleMigration(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	id, e := history.AllocateUUID()
	if e != nil {
		t.Fatal(e)
	}
	name := "dot_roles_" + strings.ReplaceAll(wireUUID(id), "-", "")
	ident := pgx.Identifier{name}.Sanitize()
	if _, e = admin.Exec(ctx, "CREATE DATABASE "+ident); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if _, e := admin.Exec(context.Background(), "DROP DATABASE "+ident); e != nil {
			t.Error(e)
		}
	}()
	if _, e = admin.Exec(ctx, "GRANT CREATE ON DATABASE "+ident+" TO dot_owner"); e != nil {
		t.Fatal(e)
	}
	cfg, e := pgx.ParseConfig(fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Database = name
	c, e := pgx.ConnectConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close(ctx)
	exec := func(q string) {
		t.Helper()
		if _, e := c.Exec(ctx, q); e != nil {
			t.Fatal(e)
		}
	}
	migration := func(name string) string {
		t.Helper()
		b, e := os.ReadFile("/src/migrations/" + name)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	exec("SET ROLE dot_owner")
	exec(migration("0001_authority.sql"))
	exec(migration("0002_runtime_grants.sql"))
	exec(`BEGIN;
    INSERT INTO dot.principals VALUES ('00000000-0000-4000-8000-000000000003','owner'),('00000000-0000-4000-8000-000000000004','legacy-strand-only');
    INSERT INTO dot.repositories(repository_id,name) VALUES ('00000000-0000-4000-8000-000000000001','migration');
    INSERT INTO dot.repository_admins VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000003');
    INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','fixture',0);
    INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002',0,'00000000-0000-4000-8000-000000000005',0,decode('600eec6d85ba38cbbc420997f2f22f2e9f8330c5f06021dd36b74c7321360578','hex'));
    INSERT INTO dot.strand_grants VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000004',1);
    COMMIT;`)
	upgrade := migration("0003_repository_roles.sql")
	if _, e = c.Exec(ctx, upgrade); e == nil || !strings.Contains(e.Error(), "legacy Strand grants require explicit disposition") {
		t.Fatal("unexpected migration result", e)
	}
	exec("ROLLBACK")
	var retained, absent bool
	if e = c.QueryRow(ctx, `SELECT (SELECT count(*) FROM dot.strand_grants WHERE role=1)=1 AND (SELECT count(*) FROM dot.repository_admins)=1, to_regclass('dot.repository_grants') IS NULL`).Scan(&retained, &absent); e != nil || !retained || !absent {
		t.Fatal(retained, absent, e)
	}
	// Synthetic explicit disposition; production upgrade must not infer it.
	exec("DELETE FROM dot.strand_grants")
	exec(upgrade)
	if e = c.QueryRow(ctx, `SELECT (SELECT count(*) FROM dot.repository_grants WHERE role=3)=1 AND (SELECT count(*) FROM dot.repository_grants WHERE role=2)=0,to_regclass('dot.strand_grants') IS NULL AND to_regclass('dot.repository_admins') IS NULL`).Scan(&retained, &absent); e != nil || !retained || !absent {
		t.Fatal(retained, absent, e)
	}
	t.Log("REPOSITORY_ACL_MIGRATION legacy grant blocks atomically; explicit synthetic disposition then Admin preserved")
}
