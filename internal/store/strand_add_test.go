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

// A successful SQL command tag is not a durable terminal. The disposable
// database administrator may suppress or substitute the insert; neither
// CREATED nor REJECTED can escape a failed exact readback.
func TestPostgresAddReceiptWriteFaults(t *testing.T) {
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
	repo, e := BootstrapRepository(ctx, bootstrap, "fixture/add-receipt-write-faults", a.Actor.Principal)
	if e != nil {
		t.Fatal(e)
	}
	newID := func() string {
		t.Helper()
		id, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		return wireUUID(id)
	}
	makeRequest := func(name string) wire.AddRequest {
		q := wire.AddRequest{Operation: "strand_add_v1", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", Repository: wireUUID(repo), Strand: newID(), Owner: wireUUID(a.Actor.Principal), Request: newID(), Name: name}
		q.Original = "v1:" + q.AuthorityID + ":" + q.ActivationID + ":" + strings.Repeat("a", 64)
		return q
	}
	seed := makeRequest("occupied")
	if got, e := a.AddStrand(ctx, seed); e != nil || got.Outcome != "CREATED" {
		t.Fatal(got, e)
	}
	state := func(t *testing.T) (out [3]int) {
		t.Helper()
		e := admin.QueryRow(ctx, `SELECT (SELECT count(*) FROM dot.strands WHERE repository_id=$1),(SELECT count(*) FROM dot.revisions WHERE repository_id=$1),(SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id=$1)`, sqlID(repo)).Scan(&out[0], &out[1], &out[2])
		if e != nil {
			t.Fatal(e)
		}
		return
	}
	for _, outcome := range []string{"CREATED", "REJECTED"} {
		for _, fault := range []struct{ name, body string }{{"skip", "RETURN NULL;"}, {"substitute", "NEW.request_digest=decode(repeat('ab',32),'hex'); RETURN NEW;"}} {
			t.Run(outcome+"/"+fault.name, func(t *testing.T) {
				name := "occupied"
				if outcome == "CREATED" {
					name = "new-" + fault.name
				}
				q := makeRequest(name)
				before := state(t)
				// Scoped fixture trigger only, no production code paths or fault hooks.
				sql := "CREATE FUNCTION dot.add_receipt_fault() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.repository_id='" + wireUUID(repo) + "'::uuid THEN " + fault.body + " END IF; RETURN NEW; END$$; CREATE TRIGGER add_receipt_fault BEFORE INSERT ON dot.strand_creation_receipt FOR EACH ROW EXECUTE FUNCTION dot.add_receipt_fault()"
				if _, e := admin.Exec(ctx, sql); e != nil {
					t.Fatal(e)
				}
				func() {
					defer func() {
						if _, e := admin.Exec(ctx, "DROP TRIGGER add_receipt_fault ON dot.strand_creation_receipt; DROP FUNCTION dot.add_receipt_fault()"); e != nil {
							t.Fatal(e)
						}
					}()
					got, e := a.AddStrand(ctx, q)
					if !errors.Is(e, history.ErrIntegrity) || got != (wire.AddReceipt{}) {
						t.Fatal("false Add terminal", got, e)
					}
					if after := state(t); after != before {
						t.Fatal("partial Add after fault", before, after)
					}
				}()
				got, e := a.AddStrand(ctx, q)
				if e != nil || !got.Valid(q) || got.Outcome != outcome {
					t.Fatal(got, e)
				}
				again, e := a.AddStrand(ctx, q)
				if e != nil || again != got {
					t.Fatal("retry was not exact", again, e)
				}
				expected := before
				expected[2]++
				if outcome == "CREATED" {
					expected[0]++
					expected[1]++
				}
				if after := state(t); after != expected {
					t.Fatal(expected, after)
				}
			})
		}
	}
}
