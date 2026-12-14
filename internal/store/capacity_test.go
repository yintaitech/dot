package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// Actual atomic acceptance boundary pairs, not planner-only assertions.
// Each fresh Strand isolates one capacity dimension.
func TestPostgresAcceptanceCapacity(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	observer, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer observer.Close(ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: owner}
	reader := Reader{Conn: conn}
	m := binding.Metadata([]byte("capacity fixture"), nil)
	type counts [6]int64
	state := func(s history.Scope) counts {
		t.Helper()
		var v counts
		e := observer.QueryRow(ctx, `SELECT
 (SELECT head_seq FROM dot.strands WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5])
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	content := func(b []byte) *history.Content {
		return &history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
	}
	pair := func(t *testing.T, n byte, valid, excess []InputChange, payload, extra map[binding.Digest][]byte, expectedContents int64) {
		t.Helper()
		s, g := recoveryFixture(t, ctx, conn, n)
		start := state(s)
		invalidKey := fixtureID(n + 2)
		raw, d := commitFixture(s, owner.Principal, invalidKey, g, nil, excess, m)
		if out, e := a.Commit(ctx, s, raw, m, d, extra); !errors.Is(e, history.ErrLimit) || out.Status != "" || state(s) != start {
			t.Fatal("limit+1 produced effects", out, e, state(s))
		}
		if out, e := a.Result(ctx, s, owner.Principal, invalidKey); e != nil || out.Status != "UNKNOWN" {
			t.Fatal("invalid request disposition", out, e)
		}
		key := fixtureID(n + 3)
		raw, d = commitFixture(s, owner.Principal, key, g, nil, valid, m)
		out, e := a.Commit(ctx, s, raw, m, d, payload)
		if e != nil || out.Status != "ACCEPTED" || out.Accepted == nil || out.Accepted.Sequence != 1 {
			t.Fatal("limit acceptance", out, e)
		}
		expected := counts{1, 2, int64(len(valid)), int64(len(valid)), expectedContents, 1}
		if state(s) != expected {
			t.Fatal("actual rows", state(s), expected)
		}
		snap, e := reader.Snapshot(ctx, s, *out.Accepted)
		if e != nil || len(snap) != len(valid) {
			t.Fatal("snapshot count", len(snap), e)
		}
		for _, x := range valid {
			if got, ok := snap[x.Path]; !ok || got.Content != *x.New {
				t.Fatal("exact descriptor", x.Path)
			}
		}
		if e = reader.Verify(ctx, s); e != nil {
			t.Fatal(e)
		}
		if got, e := a.Result(ctx, s, owner.Principal, key); e != nil || got.Accepted == nil || *got.Accepted != *out.Accepted || *got.Digest != d {
			t.Fatal("result", got, e)
		}
		t.Logf("accepted changes=%d; scoped state=%v; excess key remains UNKNOWN", len(valid), expected)
	}
	t.Run("1000 and 1001 changes", func(t *testing.T) {
		b := []byte{}
		c := content(b)
		valid := make([]InputChange, 1000)
		for i := range valid {
			valid[i] = InputChange{Path: fmt.Sprintf("f%04d", i), Operation: 1, New: c}
		}
		excess := append(append([]InputChange{}, valid...), InputChange{Path: "z", Operation: 1, New: c})
		payload := map[binding.Digest][]byte{c.Digest: b}
		pair(t, 151, valid, excess, payload, payload, 1)
	})
	t.Run("64 MiB and plus one", func(t *testing.T) {
		valid := make([]InputChange, 4)
		payload := map[binding.Digest][]byte{}
		for i := range valid {
			// Four distinct real 16 MiB files (not digest-only reuse).
			b := bytes.Repeat([]byte{byte(i + 1)}, history.MaxAssetBytes)
			c := content(b)
			valid[i] = InputChange{Path: fmt.Sprintf("f%d", i), Operation: 1, New: c}
			payload[c.Digest] = b
		}
		b := []byte{42}
		c := content(b)
		extra := map[binding.Digest][]byte{c.Digest: b}
		for d, b := range payload {
			extra[d] = b
		}
		excess := append(append([]InputChange{}, valid...), InputChange{Path: "z", Operation: 1, New: c})
		pair(t, 155, valid, excess, payload, extra, 4)
	})
	t.Run("65536 and 65537 rule bytes", func(t *testing.T) {
		b := append([]byte("#"), bytes.Repeat([]byte("x"), 65535)...)
		x := append(append([]byte{}, b...), 'x')
		c, d := content(b), content(x)
		pair(t, 159, []InputChange{{Path: ".dotignore", Operation: 1, New: c}}, []InputChange{{Path: ".dotignore", Operation: 1, New: d}}, map[binding.Digest][]byte{c.Digest: b}, map[binding.Digest][]byte{d.Digest: x}, 1)
	})
	t.Run("1000 DELETE and 1000 DELETE plus ADD", func(t *testing.T) {
		s, g := recoveryFixture(t, ctx, conn, 205)
		b := []byte("historical bytes")
		c := content(b)
		adds := make([]InputChange, 1000)
		for i := range adds {
			adds[i] = InputChange{Path: fmt.Sprintf("f%04d", i), Operation: 1, New: c}
		}
		raw, d := commitFixture(s, owner.Principal, fixtureID(207), g, nil, adds, m)
		seed, e := a.Commit(ctx, s, raw, m, d, map[binding.Digest][]byte{c.Digest: b})
		if e != nil || seed.Accepted == nil || seed.Accepted.Sequence != 1 {
			t.Fatal(seed, e)
		}
		p := *seed.Accepted
		base, e := reader.Snapshot(ctx, s, p)
		if e != nil || len(base) != 1000 {
			t.Fatal(len(base), e)
		}
		deletes := make([]InputChange, 1000)
		for i, x := range adds {
			old := base[x.Path]
			deletes[i] = InputChange{Path: x.Path, Operation: 3, Old: &old}
		}
		extra := append(append([]InputChange{}, deletes...), InputChange{Path: "z", Operation: 1, New: c})
		start := state(s)
		badKey := fixtureID(208)
		raw, d = commitFixture(s, owner.Principal, badKey, p, base, extra, m)
		if out, e := a.Commit(ctx, s, raw, m, d, nil); !errors.Is(e, history.ErrLimit) || out.Status != "" || state(s) != start {
			t.Fatal("mixed excess produced effects", out, e, state(s))
		}
		if out, e := a.Result(ctx, s, owner.Principal, badKey); e != nil || out.Status != "UNKNOWN" {
			t.Fatal(out, e)
		}
		unchanged, e := reader.Snapshot(ctx, s, p)
		if e != nil || !maps.Equal(unchanged, base) {
			t.Fatal("base changed", e)
		}
		if e = reader.Verify(ctx, s); e != nil {
			t.Fatal(e)
		}
		key := fixtureID(209)
		raw, d = commitFixture(s, owner.Principal, key, p, base, deletes, m)
		out, e := a.Commit(ctx, s, raw, m, d, nil)
		if e != nil || out.Status != "ACCEPTED" || out.Accepted == nil || out.Accepted.Sequence != 2 {
			t.Fatal(out, e)
		}
		if state(s) != (counts{2, 3, 1000, 2000, 1, 2}) {
			t.Fatal(state(s))
		}
		snap, e := reader.Snapshot(ctx, s, *out.Accepted)
		if e != nil || len(snap) != 0 {
			t.Fatal(snap, e)
		}
		historical, e := reader.Snapshot(ctx, s, p)
		if e != nil || !maps.Equal(historical, base) {
			t.Fatal("historical identity changed", e)
		}
		var tombstones int
		if e = observer.QueryRow(ctx, "SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2 AND seq=2 AND kind=2 AND digest IS NULL", scopeArgs(s)...).Scan(&tombstones); e != nil || tombstones != 1000 {
			t.Fatal(tombstones, e)
		}
		if got, e := a.Result(ctx, s, owner.Principal, key); e != nil || got.Accepted == nil || *got.Accepted != *out.Accepted || *got.Digest != d {
			t.Fatal(got, e)
		}
		if e = reader.Verify(ctx, s); e != nil {
			t.Fatal(e)
		}
		t.Log("1000 DELETE accepted with 1000 tombstones; 1000 DELETE + 1 ADD rejected without state changes")
	})

}
