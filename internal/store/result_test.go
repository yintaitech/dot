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

func TestPostgresRequestRecovery(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	connect := func() *pgx.Conn {
		t.Helper()
		c, e := pgx.Connect(ctx, dsn)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = c.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
			t.Fatal(e)
		}
		return c
	}
	c1, c2 := connect(), connect()
	defer c1.Close(ctx)
	defer c2.Close(ctx)
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(111)}
	actor := Actor{Principal: fixtureID(3)}
	a, b := Authority{Conn: c1, Actor: actor}, Authority{Conn: c2, Actor: actor}
	g := Pin{fixtureID(112), 0}
	gd := binding.Hash(binding.Join(binding.Tag("DOT-REVISION-CHANGES-V2"), s.Repository[:], s.Strand[:], g.ID[:], binding.U64(0), binding.U64(0), []byte{0}))
	tx, e := c1.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES($1,$2,'E2 recovery fixture',0)", scopeArgs(s)...); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES($1,$2,0,$3,0,$4)", append(scopeArgs(s), sqlID(g.ID), gd[:])...); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	count := func() (int64, int64) {
		t.Helper()
		var head, n int64
		e := admin.QueryRow(ctx, "SELECT head_seq,(SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2) FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", scopeArgs(s)...).Scan(&head, &n)
		if e != nil {
			t.Fatal(e)
		}
		return head, n
	}
	expect := func(h, n int64) {
		t.Helper()
		x, y := count()
		if x != h || y != n {
			t.Fatalf("head/results %d/%d want %d/%d", x, y, h, n)
		}
	}
	m := binding.Metadata([]byte("recover"), nil)
	data := []byte("exact\n")
	content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	payload := map[binding.Digest][]byte{content.Digest: data}
	changes := []InputChange{{Path: "a.md", Operation: 1, New: &content}}
	k1, k2 := fixtureID(113), fixtureID(114)
	d1, h1 := commitFixture(s, actor.Principal, k1, g, nil, changes, m)
	d2, h2 := commitFixture(s, actor.Principal, k2, g, nil, changes, m)
	if o, e := a.Result(ctx, s, actor.Principal, k1); e != nil || o.Status != "UNKNOWN" || o.Digest != nil {
		t.Fatal(o, e)
	}
	expect(0, 0)

	// Two distinct requests compete on the same base. Hold an actual SQL
	// lock while both arrive, observe both backends waiting before releasing.
	gate, e := admin.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer gate.Rollback(ctx)
	if _, e = gate.Exec(ctx, "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR UPDATE", scopeArgs(s)...); e != nil {
		t.Fatal(e)
	}
	type response struct {
		o Outcome
		e error
	}
	ch := make(chan response, 2)
	go func() { o, e := a.Commit(ctx, s, d1, m, h1, payload); ch <- response{o, e} }()
	go func() { o, e := b.Commit(ctx, s, d2, m, h2, payload); ch <- response{o, e} }()
	wait, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	for {
		var n int
		if _, e = gate.Exec(wait, "SELECT pg_stat_clear_snapshot()"); e != nil {
			t.Fatal(e)
		}
		if e = gate.QueryRow(wait, "SELECT count(*) FROM pg_stat_activity WHERE pid IN ($1,$2) AND wait_event_type='Lock'", int32(c1.PgConn().PID()), int32(c2.PgConn().PID())).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n == 2 {
			break
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-wait.Done():
			t.Fatal("both contenders did not block")
		}
	}
	if e = gate.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	var accepted, rejected Outcome
	for i := 0; i < 2; i++ {
		select {
		case r := <-ch:
			if r.e != nil {
				t.Fatal(r.e)
			}
			switch r.o.Status {
			case "ACCEPTED":
				accepted = r.o
			case "NOT_ACCEPTED":
				rejected = r.o
			default:
				t.Fatal(r.o)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if accepted.Accepted == nil || accepted.Accepted.Sequence != 1 || rejected.Reason != "CONFLICT" || accepted.Request == rejected.Request {
		t.Fatal(accepted, rejected)
	}
	expect(1, 2)
	// Discard the original response and reconstruct on another connection.
	recovered, e := b.Result(ctx, s, actor.Principal, accepted.Request)
	if e != nil || recovered.Accepted == nil || *recovered.Accepted != *accepted.Accepted || *recovered.Transaction != *accepted.Transaction || *recovered.Digest != *accepted.Digest {
		t.Fatal(recovered, e)
	}
	o, e := a.Resolve(ctx, s, actor.Principal, accepted.Request)
	if e != nil || o.Accepted == nil || *o.Accepted != *accepted.Accepted {
		t.Fatal(o, e)
	}
	o, e = a.Result(ctx, s, actor.Principal, rejected.Request)
	if e != nil || o.Reason != "CONFLICT" || *o.Digest != *rejected.Digest {
		t.Fatal(o, e)
	}
	expect(1, 2)
	p := *accepted.Accepted
	base, e := (Reader{Conn: c1}).Snapshot(ctx, s, p)
	if e != nil {
		t.Fatal(e)
	}

	// Resolve-before-commit: durable unbound barrier, regardless of input.
	k3 := fixtureID(115)
	o, e = a.Resolve(ctx, s, actor.Principal, k3)
	if e != nil || o.Reason != "RESOLVED" || o.Digest != nil || o.BaseSequence != nil {
		t.Fatal(o, e)
	}
	late := []InputChange{{Path: "late.md", Operation: 1, New: &content}}
	for _, meta := range [][]byte{m, binding.Metadata([]byte("different"), nil)} {
		raw, d := commitFixture(s, actor.Principal, k3, p, base, late, meta)
		o, e = b.Commit(ctx, s, raw, meta, d, nil)
		if e != nil || o.Reason != "RESOLVED" || o.Digest != nil {
			t.Fatal(o, e)
		}
	}
	expect(1, 3)
	o, e = b.Resolve(ctx, s, actor.Principal, k3)
	if e != nil || o.Reason != "RESOLVED" {
		t.Fatal(o, e)
	}
	expect(1, 3)

	// Same key concurrently: exactly one new revision, identical identity.
	k4 := fixtureID(116)
	raw, d := commitFixture(s, actor.Principal, k4, p, base, late, m)
	go func() { o, e := a.Commit(ctx, s, raw, m, d, nil); ch <- response{o, e} }()
	go func() { o, e := b.Commit(ctx, s, raw, m, d, nil); ch <- response{o, e} }()
	first, second := <-ch, <-ch
	if first.e != nil || second.e != nil || first.o.Accepted == nil || second.o.Accepted == nil || *first.o.Accepted != *second.o.Accepted || *first.o.Transaction != *second.o.Transaction {
		t.Fatal(first, second)
	}
	expect(2, 4)

	// Broken accepted association must not be mistaken for absence or receive
	// a new barrier. Privileged test-only damage in isolated database.
	if _, e = admin.Exec(ctx, "SET session_replication_role=replica"); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec(ctx, "DELETE FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", append(scopeArgs(s), sqlID(actor.Principal), sqlID(k4))...); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec(ctx, "SET session_replication_role=origin"); e != nil {
		t.Fatal(e)
	}
	if _, e = a.Result(ctx, s, actor.Principal, k4); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("missing association", e)
	}
	if _, e = a.Resolve(ctx, s, actor.Principal, k4); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("fabricated barrier", e)
	}
	if _, e = a.Commit(ctx, s, raw, m, d, nil); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("fabricated replay", e)
	}
	expect(2, 3)
	if _, e = admin.Exec(ctx, `INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by) VALUES($1,$2,$3,$4,1,'ACCEPTED',$5,1,2,$3)`, append(scopeArgs(s), sqlID(actor.Principal), sqlID(k4), d[:])...); e != nil {
		t.Fatal(e)
	}
	if e = (Reader{Conn: c1}).Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
	expect(2, 4)
	// No role cannot recover; Operator can recover only its own key.
	user := fixtureID(95) // created by authority test; create idempotently for independent execution
	if _, e = admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'recovery fixture user') ON CONFLICT DO NOTHING", sqlID(user)); e != nil {
		t.Fatal(e)
	}
	u := Authority{Conn: c2, Actor: Actor{Principal: user}}
	if e = a.SetRepositoryGrant(ctx, s.Repository, user, NoRole); e != nil {
		t.Fatal(e)
	}
	if _, e = u.Result(ctx, s, actor.Principal, k4); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	if _, e = u.Resolve(ctx, s, user, fixtureID(117)); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	if e = a.SetRepositoryGrant(ctx, s.Repository, user, Operator); e != nil {
		t.Fatal(e)
	}
	if _, e = u.Result(ctx, s, actor.Principal, k4); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
	if o, e = u.Result(ctx, s, user, k4); e != nil || o.Status != "UNKNOWN" {
		t.Fatal(o, e)
	}
	if o, e = a.Resolve(ctx, s, user, fixtureID(117)); e != nil || o.Owner != user || o.Digest != nil {
		t.Fatal(o, e)
	}
	var decided string
	if e = admin.QueryRow(ctx, "SELECT decided_by::text FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", append(scopeArgs(s), sqlID(user), sqlID(fixtureID(117)))...).Scan(&decided); e != nil || decided != "00000000-0000-4000-8000-000000000003" {
		t.Fatal(decided, e)
	}
	expect(2, 5)
}
