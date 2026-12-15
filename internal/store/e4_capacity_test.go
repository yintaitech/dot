package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// DD-05 §3.1 exact cumulative authority acceptance boundary. This is an
// actual accepting transaction sequence, not the synthetic history loader.
func TestPostgresE4ManifestEntryBoundary(t *testing.T) {
	if os.Getenv("DOT_E4_CAPACITY") != "1" {
		t.Skip("isolated full capacity campaign only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	c := fixtureRuntime(t, ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: c, Actor: owner}
	r := Reader{Conn: c}
	scope, p, err := a.CreateStrand(ctx, fixtureID(1), "e4-manifest-capacity")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]history.Entry{}
	empty := []byte{}
	content := history.Content{Digest: binding.Hash(empty), Length: 0}
	meta := binding.Metadata([]byte("E4 exact cumulative entry capacity"), nil)
	submit := func(changes []InputChange) (Outcome, history.UUID, error) {
		t.Helper()
		req, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		raw, d := commitFixture(scope, owner.Principal, req, p, base, changes, meta)
		out, e := a.Commit(ctx, scope, raw, meta, d, map[binding.Digest][]byte{content.Digest: empty})
		return out, req, e
	}
	// Disjoint 11-directory branches plus one file = 12 entries each.
	for start := 0; start < 8333; start += 1000 {
		end := min(start+1000, 8333)
		batch := make([]InputChange, 0, end-start)
		for i := start; i < end; i++ {
			path := fmt.Sprintf("d%05d/", i) + strings.Repeat("d/", 10) + "x"
			batch = append(batch, InputChange{Path: path, Operation: 1, New: &content})
		}
		out, _, e := submit(batch)
		if e != nil || out.Accepted == nil {
			t.Fatal("capacity build", start, e, out.Status)
		}
		p = *out.Accepted
		base, e = r.Snapshot(ctx, scope, p)
		if e != nil || len(base) != end {
			t.Fatal(end, len(base), e)
		}
	}
	out, _, e := submit([]InputChange{{Path: "zz/a/b/x", Operation: 1, New: &content}})
	if e != nil || out.Accepted == nil {
		t.Fatal("exact 100000", e)
	}
	p = *out.Accepted
	base, e = r.Snapshot(ctx, scope, p)
	if e != nil || len(base) != 8334 {
		t.Fatal(e, len(base))
	}
	exact := p
	var countBefore int64
	if e = c.QueryRow(ctx, "SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&countBefore); e != nil {
		t.Fatal(e)
	}
	out, req, e := submit([]InputChange{{Path: "zzzz", Operation: 1, New: &content}})
	if !errors.Is(e, history.ErrLimit) || out.Accepted != nil {
		t.Fatal("excess accepted", out, e)
	}
	var headAfter int64
	if e = c.QueryRow(ctx, "SELECT head_seq FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&headAfter); e != nil || headAfter != int64(p.Sequence) {
		t.Fatal(headAfter, p.Sequence, e)
	}
	var countAfter int64
	if e = c.QueryRow(ctx, "SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&countAfter); e != nil || countBefore != countAfter {
		t.Fatal(countBefore, countAfter, e)
	}
	if got, e := a.Result(ctx, scope, owner.Principal, req); e != nil || got.Status != "UNKNOWN" {
		t.Fatal(got, e)
	}
	unchanged, e := r.Snapshot(ctx, scope, p)
	if e != nil || !maps.Equal(unchanged, base) {
		t.Fatal("prior changed", e)
	}
	if e = r.Verify(ctx, scope); e != nil {
		t.Fatal(e)
	}
	// Record the exact materializable pin independently of subsequent shrink.
	t.Logf("E4_ENTRY_BOUNDARY exact=100000 assets=8334 excess=REJECT scope=%s pin=%s", wireUUID(scope.Strand), wireUUID(exact.ID))
	old := base["zz/a/b/x"]
	// Delete and then add equivalent capacity as a later transaction (no
	// persisted historical directory count). Avoid supplied payload on delete.
	req, e = history.AllocateUUID()
	if e != nil {
		t.Fatal(e)
	}
	raw, d := commitFixture(scope, owner.Principal, req, p, base, []InputChange{{Path: "zz/a/b/x", Operation: 3, Old: &old}}, meta)
	out, e = a.Commit(ctx, scope, raw, meta, d, nil)
	if e != nil || out.Accepted == nil {
		t.Fatal(e)
	}
	p = *out.Accepted
	base, e = r.Snapshot(ctx, scope, p)
	if e != nil {
		t.Fatal(e)
	}
	out, _, e = submit([]InputChange{{Path: "zzz/a/b/y", Operation: 1, New: &content}})
	if e != nil || out.Accepted == nil {
		t.Fatal(e)
	}
	p = *out.Accepted
	final, e := r.Snapshot(ctx, scope, p)
	if e != nil || len(final) != 8334 {
		t.Fatal(e, len(final))
	}
	if e = r.Verify(ctx, scope); e != nil {
		t.Fatal(e)
	}
	t.Logf("E4_ENTRY_BOUNDARY shrink and equivalent later growth verified final_pin=%s", wireUUID(p.ID))
}
