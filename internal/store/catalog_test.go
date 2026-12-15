package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPostgresCatalogCreation(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	bootstrap, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer bootstrap.Close(ctx)
	if _, e = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: owner}
	if _, e = BootstrapRepository(ctx, conn, "not runtime", owner.Principal); e == nil {
		t.Fatal("runtime bootstrapped")
	}
	if _, e = BootstrapRepository(ctx, bootstrap, "unknown", fixtureID(194)); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	repo, e := BootstrapRepository(ctx, bootstrap, "E2 test repo", owner.Principal)
	if e != nil {
		t.Fatal(e)
	}
	s, p, e := a.CreateStrand(ctx, repo, "same name")
	if e != nil || p.Sequence != 0 || s.Repository != repo {
		t.Fatal(s, p, e)
	}
	r := Reader{Conn: conn}
	if m, e := r.Snapshot(ctx, s, p); e != nil || len(m) != 0 {
		t.Fatal(m, e)
	}
	s2, p2, e := a.CreateStrand(ctx, repo, "same name")
	if e != nil || s2 == s || p2.ID == p.ID {
		t.Fatal(s2, p2, e)
	}
	user := fixtureID(195)
	if _, e = admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'catalog user') ON CONFLICT DO NOTHING", sqlID(user)); e != nil {
		t.Fatal(e)
	}
	if e = a.SetRepositoryGrant(ctx, repo, user, Operator); e != nil {
		t.Fatal(e)
	}
	u := Authority{Conn: conn, Actor: Actor{Principal: user}}
	created, p3, e := u.CreateStrand(ctx, repo, "operator-created")
	if e != nil || created.Repository != repo || p3.Sequence != 0 {
		t.Fatal(created, p3, e)
	}
	if e = u.AdmitRead(ctx, s2); e != nil {
		t.Fatal(e)
	}
	if e = u.SetRepositoryGrant(ctx, repo, user, Admin); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	if _, _, e = u.CreateStrand(ctx, fixtureID(1), "cross-repo"); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	// Real SQL failure of genesis insertion after the Strand insert; both
	// tables must retain their original row count.
	if _, e = admin.Exec(ctx, `CREATE FUNCTION dot.catalog_fail() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.seq=0 THEN RAISE EXCEPTION 'fixture genesis fault'; END IF; RETURN NEW; END$$; CREATE TRIGGER catalog_fail BEFORE INSERT ON dot.revisions FOR EACH ROW EXECUTE FUNCTION dot.catalog_fail()`); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if _, e := admin.Exec(ctx, "DROP TRIGGER catalog_fail ON dot.revisions; DROP FUNCTION dot.catalog_fail()"); e != nil {
			t.Fatal(e)
		}
	}()
	if _, _, e = a.CreateStrand(ctx, repo, "fault"); e == nil {
		t.Fatal("genesis failure accepted")
	}
	var strands, revisions int
	if e = admin.QueryRow(ctx, "SELECT (SELECT count(*) FROM dot.strands WHERE repository_id=$1),(SELECT count(*) FROM dot.revisions WHERE repository_id=$1)", sqlID(repo)).Scan(&strands, &revisions); e != nil || strands != 3 || revisions != 3 {
		t.Fatal(strands, revisions, e)
	}
	if e = r.VerifyAuthorityOffline(ctx); e != nil {
		t.Fatal(e)
	}
}
