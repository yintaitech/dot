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

func TestPostgresExpectedHeaderReadback(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	s, g := recoveryFixture(t, ctx, conn, 197)
	actor := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: actor}
	data := []byte("readback")
	c := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	m := binding.Metadata([]byte("header"), nil)
	key := fixtureID(199)
	raw, d := commitFixture(s, actor.Principal, key, g, nil, []InputChange{{Path: "x", Operation: 1, New: &c}}, m)
	payload := map[binding.Digest][]byte{c.Digest: data}
	if _, e = admin.Exec(ctx, `CREATE FUNCTION dot.header_substitute() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.seq>0 THEN NEW.transaction_id='00000000-0000-4000-8000-0000000000c8'::uuid; END IF; RETURN NEW; END$$; CREATE TRIGGER header_substitute BEFORE INSERT ON dot.revisions FOR EACH ROW EXECUTE FUNCTION dot.header_substitute()`); e != nil {
		t.Fatal(e)
	}
	dropped := false
	drop := func() {
		if _, e := admin.Exec(ctx, "DROP TRIGGER header_substitute ON dot.revisions; DROP FUNCTION dot.header_substitute()"); e != nil {
			t.Fatal(e)
		}
		dropped = true
	}
	defer func() {
		if !dropped {
			drop()
		}
	}()
	if out, e := a.Commit(ctx, s, raw, m, d, payload); !errors.Is(e, history.ErrIntegrity) || out.Status != "" {
		t.Fatal("substituted header accepted", out, e)
	}
	var head, revs, assets, versions, contents, results int
	if e = admin.QueryRow(ctx, `SELECT (SELECT head_seq FROM dot.strands WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&head, &revs, &assets, &versions, &contents, &results); e != nil || head != 0 || revs != 1 || assets != 0 || versions != 0 || contents != 0 || results != 0 {
		t.Fatal(head, revs, assets, versions, contents, results, e)
	}
	if o, e := a.Result(ctx, s, actor.Principal, key); e != nil || o.Status != "UNKNOWN" {
		t.Fatal(o, e)
	}
	drop()
	if o, e := a.Commit(ctx, s, raw, m, d, payload); e != nil || o.Status != "ACCEPTED" {
		t.Fatal(o, e)
	}
	if e = (Reader{Conn: conn}).Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
}
