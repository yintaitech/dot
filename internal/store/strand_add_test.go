package store

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresStrandAddTerminal(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	bootstrap, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer bootstrap.Close(ctx)
	if _, e = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	a := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: fixtureID(3)}}
	repo, e := BootstrapRepository(ctx, bootstrap, "fixture/repo-local receipt fixture", a.Actor.Principal)
	if e != nil {
		t.Fatal(e)
	}
	id := func() string {
		v, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		return wireUUID(v)
	}
	q := wire.AddRequest{Operation: "strand_add_v1", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", Repository: wireUUID(repo), Strand: id(), Owner: wireUUID(a.Actor.Principal), Request: id(), Name: "customer"}
	q.Original = "v1:" + q.AuthorityID + ":" + q.ActivationID + ":" + strings.Repeat("a", 64)
	got, e := a.AddStrand(ctx, q)
	if e != nil || got.Outcome != "CREATED" || !got.Valid(q) {
		t.Fatal(got, e)
	}
	again, e := a.AddStrand(ctx, q)
	if e != nil || again != got {
		t.Fatal(again, e)
	}
	conflict := q
	conflict.Request = id()
	conflict.Strand = id()
	refused, e := a.AddStrand(ctx, conflict)
	if e != nil || refused.Outcome != "REJECTED" || refused.Reason != "NAME_CONFLICT" {
		t.Fatal(refused, e)
	}
	again, e = a.AddStrand(ctx, conflict)
	if e != nil || again != refused {
		t.Fatal(again, e)
	}
	conflict.Name = "renamed"
	if _, e = a.AddStrand(ctx, conflict); !errors.Is(e, ErrBindingMismatch) {
		t.Fatal(e)
	}
	var n, receipts int
	if e = a.Conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM dot.strands WHERE repository_id=$1),(SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id=$1)", sqlID(repo)).Scan(&n, &receipts); e != nil || n != 1 || receipts != 2 {
		t.Fatal(n, receipts, e)
	}
	// A internally valid complete prefix cannot authorize a contradictory
	// old known revision at the same sequence.
	qread := wire.SnapshotRequest{CheckHead: true, KnownRevision: id(), KnownSequence: "0"}
	sid, _ := history.ParseUUID(q.Strand)
	if _, _, _, e = (Reader{Conn: a.Conn}).ReadContinuousSnapshotBytes(ctx, history.Scope{Repository: repo, Strand: sid}, qread); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal(e)
	}
	qread.KnownRevision = got.Genesis
	if _, p, head, e := (Reader{Conn: a.Conn}).ReadContinuousSnapshotBytes(ctx, history.Scope{Repository: repo, Strand: sid}, qread); e != nil || p != head || wireUUID(head.ID) != got.Genesis {
		t.Fatal(p, head, e)
	}
}

// Real oracle history is internally valid through R7. A locally known
// different R6 must not be replaced merely because R7 has higher sequence.
func TestPostgresKnownHeadHigherPrefix(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r := Reader{Conn: fixtureRuntime(t, ctx)}
	scope := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	req := wire.SnapshotRequest{CheckHead: true, KnownRevision: wireUUID(fixtureID(60)), KnownSequence: "6"}
	files, p, head, e := r.ReadContinuousSnapshotBytes(ctx, scope, req)
	if e != nil || p != (Pin{fixtureID(70), 7}) || p != head || files == nil {
		t.Fatal(p, head, e)
	}
	// Exact old known watermark must be verified even when explicitly
	// checking out an earlier historical version.
	req.RevisionID = wireUUID(fixtureID(5))
	_, p, head, e = r.ReadContinuousSnapshotBytes(ctx, scope, req)
	if e != nil || p.Sequence != 0 || head.Sequence != 7 {
		t.Fatal(p, head, e)
	}
	fork, e := history.AllocateUUID()
	if e != nil {
		t.Fatal(e)
	}
	req.KnownRevision = wireUUID(fork)
	if got, _, _, e := r.ReadContinuousSnapshotBytes(ctx, scope, req); !errors.Is(e, history.ErrIntegrity) || got != nil {
		t.Fatal("accepted replaced known R6 under higher R7", e)
	}
	req.KnownRevision = wireUUID(fixtureID(60))
	req.KnownSequence = "5"
	if got, _, _, e := r.ReadContinuousSnapshotBytes(ctx, scope, req); !errors.Is(e, history.ErrIntegrity) || got != nil {
		t.Fatal("accepted mismatched known sequence", e)
	}
}
