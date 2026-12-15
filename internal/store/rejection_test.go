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

// All four new rejection paths must check the actual persisted terminal,
// including valid-looking substitutions that pass SQL CHECK/FK constraints.
func TestPostgresRejectedTerminalReadback(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	actor := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: actor}
	reader := Reader{Conn: conn}
	target := fixtureID(210)
	if _, e = admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'rejection owner') ON CONFLICT DO NOTHING", sqlID(target)); e != nil {
		t.Fatal(e)
	}
	s, g := recoveryFixture(t, ctx, conn, 211)
	b := []byte("seed")
	c := history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
	m := binding.Metadata([]byte("seed"), nil)
	raw, d := commitFixture(s, actor.Principal, fixtureID(213), g, nil, []InputChange{{Path: "seed", Operation: 1, New: &c}}, m)
	seed, e := a.Commit(ctx, s, raw, m, d, map[binding.Digest][]byte{c.Digest: b})
	if e != nil || seed.Accepted == nil {
		t.Fatal(seed, e)
	}
	p := *seed.Accepted
	base, e := reader.Snapshot(ctx, s, p)
	if e != nil {
		t.Fatal(e)
	}
	// Observe the full scoped table rows, not only counts.
	state := func(t *testing.T) string {
		t.Helper()
		var result string
		e := admin.QueryRow(ctx, `SELECT jsonb_build_array(
 (SELECT to_jsonb(s) FROM dot.strands s WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(r) ORDER BY seq) FROM dot.revisions r WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(a) ORDER BY asset_id) FROM dot.assets a WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(v) ORDER BY asset_id,seq) FROM dot.asset_versions v WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(c) ORDER BY digest) FROM dot.contents c WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(q) ORDER BY owner_principal_id,request_id) FROM dot.request_results q WHERE repository_id=$1 AND strand_id=$2))::text`, scopeArgs(s)...).Scan(&result)
		if e != nil {
			t.Fatal(e)
		}
		return result
	}
	for _, reason := range []string{"RESOLVED", "CONFLICT", "NO_CHANGES", "METADATA_ONLY"} {
		t.Run(reason, func(t *testing.T) {
			owner := actor.Principal
			if reason == "RESOLVED" {
				owner = target
			} // Admin resolving another owner
			key, e := history.AllocateUUID()
			if e != nil {
				t.Fatal(e)
			}
			var desc []byte
			var digest binding.Digest
			var metadata []byte
			if reason == "CONFLICT" {
				metadata = m
				desc, digest = commitFixture(s, owner, key, g, nil, []InputChange{{Path: "seed", Operation: 1, New: &c}}, metadata)
			} else if reason != "RESOLVED" {
				if reason == "METADATA_ONLY" {
					metadata = m
				}
				desc, digest = commitFixture(s, owner, key, p, base, nil, metadata)
			}
			invoke := func() (Outcome, error) {
				if reason == "RESOLVED" {
					return a.Resolve(ctx, s, owner, key)
				}
				return a.Commit(ctx, s, desc, metadata, digest, nil)
			}
			faults := []struct{ name, body string }{
				{"skip", "RETURN NULL;"},
				{"key", "NEW.request_id='00000000-0000-4000-8000-0000000000dc'::uuid; RETURN NEW;"},
			}
			if reason == "RESOLVED" {
				faults = append(faults, struct{ name, body string }{"resolver", "NEW.decided_by=NEW.owner_principal_id; RETURN NEW;"})
			} else {
				faults = append(faults, struct{ name, body string }{"digest", "NEW.input_digest=decode(repeat('ab',32),'hex'); RETURN NEW;"})
				if reason == "NO_CHANGES" || reason == "METADATA_ONLY" {
					faults = append(faults, struct{ name, body string }{"reason", "NEW.reason='CONFLICT'; RETURN NEW;"}, struct{ name, body string }{"base", "NEW.base_seq=0; RETURN NEW;"})
				}
			}
			for _, fault := range faults {
				t.Run(fault.name, func(t *testing.T) {
					before := state(t)
					q := "CREATE FUNCTION dot.reject_fault() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN " + fault.body + " END$$; CREATE TRIGGER reject_fault BEFORE INSERT ON dot.request_results FOR EACH ROW EXECUTE FUNCTION dot.reject_fault()"
					if _, e := admin.Exec(ctx, q); e != nil {
						t.Fatal(e)
					}
					defer func() {
						if _, e := admin.Exec(ctx, "DROP TRIGGER reject_fault ON dot.request_results; DROP FUNCTION dot.reject_fault()"); e != nil {
							t.Fatal(e)
						}
					}()
					if out, e := invoke(); !errors.Is(e, history.ErrIntegrity) || out.Status != "" {
						t.Fatal("false terminal", out, e)
					}
					if after := state(t); after != before {
						t.Fatal("partial mutation after rejection fault", before, after)
					}
					if out, e := a.Result(ctx, s, owner, key); e != nil || out.Status != "UNKNOWN" {
						t.Fatal(out, e)
					}
					if e := reader.Verify(ctx, s); e != nil {
						t.Fatal(e)
					}
				})
			}
			out, e := invoke()
			if e != nil || out.Status != "NOT_ACCEPTED" || out.Reason != reason {
				t.Fatal(out, e)
			}
			got, e := a.Result(ctx, s, owner, key)
			if e != nil || got.Status != out.Status || got.Reason != reason {
				t.Fatal(got, e)
			}
			if reason == "RESOLVED" {
				if got.Digest != nil || got.BaseSequence != nil {
					t.Fatal(got)
				}
				// Actual late commit by original owner must encounter the recovered
				// barrier, rather than silently accepting after a false rejection.
				if e = a.SetRepositoryGrant(ctx, s.Repository, target, Operator); e != nil {
					t.Fatal(e)
				}
				u := Authority{Conn: conn, Actor: Actor{Principal: target}}
				raw, d := commitFixture(s, target, key, p, base, []InputChange{{Path: "late", Operation: 1, New: &c}}, m)
				if late, e := u.Commit(ctx, s, raw, m, d, nil); e != nil || late.Reason != "RESOLVED" || late.Digest != nil {
					t.Fatal(late, e)
				}
			} else {
				if got.Digest == nil || *got.Digest != digest {
					t.Fatal(got)
				}
				if replay, e := invoke(); e != nil || replay.Reason != reason {
					t.Fatal(replay, e)
				}
				other := binding.Metadata([]byte("different"), nil)
				raw, d := commitFixture(s, owner, key, p, base, []InputChange{{Path: "late", Operation: 1, New: &c}}, other)
				if _, e = a.Commit(ctx, s, raw, other, d, nil); !errors.Is(e, ErrBindingMismatch) {
					t.Fatal(e)
				}
			}
			if e = reader.Verify(ctx, s); e != nil {
				t.Fatal(e)
			}
		})
	}
}
