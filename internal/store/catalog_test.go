package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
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
	q := wire.CatalogRequest{Operation: "repository_catalog", Name: "E2 test repo"}
	row, list, e := a.repositoryCatalog(ctx, q)
	if e != nil || row == nil || row.RepositoryID != wireUUID(repo) || len(list) != 0 {
		t.Fatal(row, list, e)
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
	row, list, e = u.repositoryCatalog(ctx, q)
	if e != nil || row == nil || row.Role != "operator" || len(list) != 3 {
		t.Fatal(row, list, e)
	}
	expected := map[string]string{wireUUID(s.Strand): wireUUID(p.ID), wireUUID(s2.Strand): wireUUID(p2.ID), wireUUID(created.Strand): wireUUID(p3.ID)}
	last := ""
	for _, member := range list {
		if member.StrandID <= last || member.RepositoryID != wireUUID(repo) || member.Sequence != "0" || member.RevisionID != expected[member.StrandID] || member.Role != "operator" {
			t.Fatal("wrong set-query exact pin", member)
		}
		last = member.StrandID
		delete(expected, member.StrandID)
	}
	if len(expected) != 0 {
		t.Fatal("missing catalogue members", expected)
	}
	if _, _, e = u.repositoryCatalog(ctx, wire.CatalogRequest{RepositoryID: wireUUID(fixtureID(1))}); !errors.Is(e, ErrUnavailable) {
		t.Fatal("cross repository catalog", e)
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

func TestPostgresCatalogLabelBoundary(t *testing.T) {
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
	bootstrap, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer bootstrap.Close(ctx)
	if _, e = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	a := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: fixtureID(3)}}
	name := strings.Repeat("é", history.MaxCatalogLabelBytes/2)
	oversized := name + "a"
	if _, e = BootstrapRepository(ctx, bootstrap, oversized, a.Actor.Principal); !errors.Is(e, ErrInvalidInput) {
		t.Fatal("oversized repository", e)
	}
	repo, e := BootstrapRepository(ctx, bootstrap, name, a.Actor.Principal)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.CreateStrand(ctx, repo, oversized); !errors.Is(e, ErrInvalidInput) {
		t.Fatal("oversized strand", e)
	}
	s, _, e := a.CreateStrand(ctx, repo, name)
	if e != nil {
		t.Fatal(e)
	}
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: wireUUID(a.Actor.Principal)}
	q := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, RepositoryID: wireUUID(repo)}
	row, members, e := a.repositoryCatalog(ctx, q)
	if e != nil || row.Name != name || len(members) != 1 || members[0].Name != name {
		t.Fatal("valid boundary must sync", e)
	}
	// Inject a legacy out-of-contract label through the disposable admin only.
	// It must fail closed with a typed LIMIT, not silently drop the member.
	if _, e = admin.Exec(ctx, "UPDATE dot.strands SET name=$1 WHERE repository_id=$2 AND strand_id=$3", oversized, sqlID(repo), sqlID(s.Strand)); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if _, e := admin.Exec(ctx, "UPDATE dot.strands SET name=$1 WHERE repository_id=$2 AND strand_id=$3", name, sqlID(repo), sqlID(s.Strand)); e != nil {
			t.Error(e)
		}
	}()
	var in, out bytes.Buffer
	if e = wire.WriteCatalogRequest(&in, q); e != nil {
		t.Fatal(e)
	}
	if e = a.ServeCatalog(ctx, &in, &out, id); !errors.Is(e, history.ErrLimit) {
		t.Fatal("legacy label diagnostic", e)
	}
	// Match the SSH adapter: a standalone Error frame, followed by EOF.
	// ReceiveCatalog is the successful-stream decoder, not the dispatcher.
	first, e := wire.ReadFrame(&out)
	if e != nil || !errors.Is(wire.ReadCatalogError(first, q), wire.ErrLogLimit) || wire.RequireEOF(&out) != nil {
		t.Fatal("partial catalogue or wrong error", e, first.Type)
	}
}
