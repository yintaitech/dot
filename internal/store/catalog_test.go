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
	"github.com/yintaitech/dot/internal/binding"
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
	if _, e = BootstrapRepository(ctx, conn, "fixture/not runtime", owner.Principal); e == nil {
		t.Fatal("runtime bootstrapped")
	}
	if _, e = BootstrapRepository(ctx, bootstrap, "fixture/unknown", fixtureID(194)); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	repo, e := BootstrapRepository(ctx, bootstrap, "fixture/E2 test repo", owner.Principal)
	if e != nil {
		t.Fatal(e)
	}
	q := wire.CatalogRequest{Operation: "repository_catalog", Name: "fixture/E2 test repo"}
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
	if _, _, e = a.CreateStrand(ctx, repo, "same name"); e == nil {
		t.Fatal("duplicate name accepted")
	}
	s2, p2, e := a.CreateStrand(ctx, repo, "second name")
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
	name := "fixture/" + strings.Repeat("é", 127) + "a"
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
	strandName := strings.Repeat("é", 127) + "a"
	s, _, e := a.CreateStrand(ctx, repo, strandName)
	if e != nil {
		t.Fatal(e)
	}
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: wireUUID(a.Actor.Principal)}
	q := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, RepositoryID: wireUUID(repo)}
	row, members, e := a.repositoryCatalog(ctx, q)
	if e != nil || row.Name != name || len(members) != 1 || members[0].Name != strandName {
		t.Fatal("valid boundary must sync", e)
	}
	// Database constraint applies even to direct SQL.
	if _, e = admin.Exec(ctx, "UPDATE dot.strands SET name=$1 WHERE repository_id=$2 AND strand_id=$3", oversized, sqlID(repo), sqlID(s.Strand)); e == nil {
		t.Fatal("database accepted invalid Strand name")
	}
}

func TestPostgresCatalogMetadataProjection(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	bootstrap, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer bootstrap.Close(ctx)
	if _, err = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil {
		t.Fatal(err)
	}
	a := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: fixtureID(3)}}
	repo, err := BootstrapRepository(ctx, bootstrap, "fixture/catalog metadata projection", a.Actor.Principal)
	if err != nil {
		t.Fatal(err)
	}
	s, genesis, err := a.CreateStrand(ctx, repo, "customer")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("fact")
	content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	contextValue := []byte("not projected")
	metadata := binding.Metadata([]byte("latest update"), &contextValue)
	desc, digest := commitFixture(s, a.Actor.Principal, fixtureID(196), genesis, nil, []InputChange{{Path: "fact.txt", Operation: 1, New: &content}}, metadata)
	accepted, err := a.Commit(ctx, s, desc, metadata, digest, map[binding.Digest][]byte{content.Digest: data})
	if err != nil || accepted.Status != "ACCEPTED" || accepted.Accepted == nil || accepted.Accepted.Sequence != 1 {
		t.Fatal(accepted, err)
	}
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: wireUUID(a.Actor.Principal)}
	q := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, RepositoryID: wireUUID(repo)}
	exchange := func(q wire.CatalogRequest) wire.CatalogResult {
		t.Helper()
		var input, output bytes.Buffer
		if err := wire.WriteHello(&input); err != nil {
			t.Fatal(err)
		}
		if err := wire.WriteCatalogRequest(&input, q); err != nil {
			t.Fatal(err)
		}
		if err := a.ServeSession(ctx, &input, &output, id, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if _, err := wire.ReadHelloAck(&output, id.AuthorityID, id.ActivationID); err != nil {
			t.Fatal(err)
		}
		r, err := wire.ReceiveCatalog(&output, q)
		if err != nil || len(r.Strands) != 1 {
			t.Fatal(r, err)
		}
		return r
	}
	legacy := exchange(q).Strands[0]
	if legacy.Sequence != "1" || legacy.Commitment != "" || legacy.Message != "" || legacy.CommittedAt != "" {
		t.Fatal("legacy catalog changed", legacy)
	}
	q.Operation = wire.RepositoryCatalogMetadataOperation
	projected := exchange(q).Strands[0]
	var commitment string
	var committedAt time.Time
	if err := admin.QueryRow(ctx, "SELECT encode(change_digest,'hex'),accepted_at FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=1", scopeArgs(s)...).Scan(&commitment, &committedAt); err != nil {
		t.Fatal(err)
	}
	if projected.Message != "latest update" || projected.Commitment != commitment || projected.CommittedAt != committedAt.UTC().Format(time.RFC3339Nano) {
		t.Fatal("wrong committed projection", projected)
	}
	projected.Commitment, projected.Message, projected.CommittedAt = "", "", ""
	if projected != legacy {
		t.Fatal("metadata query changed the exact captured pin", projected, legacy)
	}
	// Only after a real accepted fixture commit, check the read-side size
	// boundary on this disposable test row. Restore the exact original bytes.
	updateMetadata := func(value []byte) error {
		_, err := admin.Exec(ctx, "UPDATE dot.revisions SET metadata=$3 WHERE repository_id=$1 AND strand_id=$2 AND seq=1", append(scopeArgs(s), value)...)
		return err
	}
	defer func() {
		if err := updateMetadata(metadata); err != nil {
			t.Error("restore fixture metadata", err)
		}
	}()
	if err := updateMetadata(make([]byte, 36929)); err != nil {
		t.Fatal(err)
	}
	if _, rows, err := a.repositoryCatalog(ctx, q); !errors.Is(err, history.ErrIntegrity) || rows != nil {
		t.Fatal("oversize projection did not fail closed", err)
	}
	q.Operation = "repository_catalog"
	if got := exchange(q).Strands[0]; got != legacy {
		t.Fatal("legacy query inspected projection-only metadata", got)
	}
}
