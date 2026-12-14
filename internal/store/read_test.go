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

func fixtureID(n byte) history.UUID {
	var u history.UUID
	u[6] = 0x40
	u[8] = 0x80
	u[15] = n
	return u
}

// Runs ONLY inside the disposable PG17 CI container after independent SQL
// fixture generation. No external configurable DSN. Admin used for isolated
// damage injection; actual read/reuse calls use nonowner SET ROLE.
func TestPostgresHistory(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	conn, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close(ctx)
	if _, e = conn.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
		t.Fatal(e)
	}
	r := Reader{Conn: conn}
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	p1 := Pin{fixtureID(6), 1}
	p2 := Pin{fixtureID(20), 2}
	p3 := Pin{fixtureID(30), 3}
	p4 := Pin{fixtureID(40), 4}
	p5 := Pin{fixtureID(50), 5}
	for _, tc := range []struct {
		p     Pin
		asset byte
		count int
	}{{p1, 8, 1}, {p2, 8, 1}, {p3, 0, 0}, {p4, 43, 1}, {p5, 43, 2}} {
		m, e := r.Snapshot(ctx, s, tc.p)
		if e != nil || len(m) != tc.count {
			t.Fatalf("R%d snapshot %v %v", tc.p.Sequence, m, e)
		}
		if tc.asset != 0 && m["facts.md"].Asset != fixtureID(tc.asset) {
			t.Fatal("identity mismatch")
		}
	}
	v, b, e := r.ReadVersion(ctx, s, fixtureID(9))
	if e != nil || v.Asset != fixtureID(8) || string(b) != "hello\n" {
		t.Fatalf("old bytes: %v %q %v", v, b, e)
	}
	v, b, e = r.ReadVersion(ctx, s, fixtureID(33))
	if e != nil || v.Content != nil || b != nil || v.Sequence != 3 {
		t.Fatal("tombstone mismatch", v, e)
	}
	v, b, e = r.ReadVersion(ctx, s, fixtureID(54))
	if e != nil || v.Content == nil || len(b) != 0 {
		t.Fatal("empty content mismatch", e)
	}
	if _, _, e = r.ReadVersion(ctx, s, fixtureID(99)); !errors.Is(e, ErrUnavailable) {
		t.Fatal("unknown version", e)
	}
	d, e := r.Diff(ctx, s, p1, p4)
	if e != nil || len(d) != 2 || d[0].Operation != 3 || d[1].Operation != 1 {
		t.Fatal("identity diff", d, e)
	}
	d, e = r.Diff(ctx, s, p1, p2)
	if e != nil || len(d) != 1 || d[0].Operation != 2 {
		t.Fatal("modify diff", d, e)
	}
	if e = r.Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Snapshot(ctx, s, Pin{fixtureID(6), 2}); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("wrong pin", e)
	}
	other := history.Scope{Repository: s.Repository, Strand: fixtureID(99)}
	if _, _, e = r.ReadVersion(ctx, other, fixtureID(9)); !errors.Is(e, ErrUnavailable) {
		t.Fatal("scope", e)
	}
	// Existing same-scope content reuse, under an explicit rolled-back fixture tx.
	tx, e := conn.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	content := history.Content{Digest: binding.Hash([]byte("hello\n")), Length: 6}
	if e = ReuseContent(ctx, tx, s, content, nil); e != nil {
		tx.Rollback(ctx)
		t.Fatal(e)
	}
	if e = ReuseContent(ctx, tx, s, content, []byte("hello\n")); e != nil {
		tx.Rollback(ctx)
		t.Fatal(e)
	}
	if e = tx.Rollback(ctx); e != nil {
		t.Fatal(e)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := admin.Exec(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	// Old unused byte corruption: current manifest succeeds structurally;
	// explicit old read and full verify detect corruption.
	oldHash := binding.Hash([]byte("bye\n"))
	exec("UPDATE dot.contents SET bytes=$1 WHERE repository_id=$2 AND strand_id=$3 AND digest=$4", []byte("bad\n"), sqlID(s.Repository), sqlID(s.Strand), oldHash[:])
	if _, e = r.Snapshot(ctx, s, p5); e != nil {
		t.Fatal("unused old byte wrongly required by structural read", e)
	}
	if _, _, e = r.ReadVersion(ctx, s, fixtureID(23)); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("old corruption missed", e)
	}
	if e = r.Verify(ctx, s); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("full verify missed corruption", e)
	}
	exec("UPDATE dot.contents SET bytes=$1 WHERE repository_id=$2 AND strand_id=$3 AND digest=$4", []byte("bye\n"), sqlID(s.Repository), sqlID(s.Strand), oldHash[:])
	// Commitment binds metadata. Missing tombstone must not resurrect old asset.
	exec("UPDATE dot.revisions SET metadata=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=2", []byte("tampered"), sqlID(s.Repository), sqlID(s.Strand))
	if _, e = r.Snapshot(ctx, s, p5); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("metadata corruption missed", e)
	}
	if _, _, e = r.ReadVersion(ctx, s, fixtureID(99)); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("corruption misreported as absent", e)
	}
	exec("UPDATE dot.revisions SET metadata=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=2", binding.Metadata([]byte("fixture R2"), nil), sqlID(s.Repository), sqlID(s.Strand))
	exec("DELETE FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2 AND seq=3", sqlID(s.Repository), sqlID(s.Strand))
	if _, e = r.Snapshot(ctx, s, p5); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("missing tombstone missed", e)
	}
	exec("INSERT INTO dot.asset_versions(repository_id,strand_id,asset_id,seq,version_id,kind,digest) VALUES($1,$2,$3,3,$4,2,NULL)", sqlID(s.Repository), sqlID(s.Strand), sqlID(fixtureID(8)), sqlID(fixtureID(33)))
	if e = r.Verify(ctx, s); e != nil {
		t.Fatal("restored fixture", e)
	}
}
