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

// This opt-in disposable-PG suite concerns only per-Strand live state. It
// neither invokes the repository scale campaign nor repeats L07/L08.
func TestPostgresE5LiveCapacity(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" || os.Getenv("DOT_E5_LIVE_CAPACITY") != "1" {
		t.Skip("opt-in disposable E5 live-capacity fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	observer, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(context.Background())
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: owner}
	reader := Reader{Conn: conn}
	metadata := binding.Metadata([]byte("E5 live capacity"), nil)

	type state struct {
		scope    history.Scope
		pin      Pin
		manifest map[string]history.Entry
	}
	fresh := func(t *testing.T, name string) state {
		t.Helper()
		s, p, e := a.CreateStrand(ctx, fixtureID(1), name)
		if e != nil || p.Sequence != 0 {
			t.Fatal(s, p, e)
		}
		return state{s, p, nil}
	}
	digestRows := func(t *testing.T, s history.Scope) [6]string {
		t.Helper()
		var sum [6]string
		// These are fixed fixture-owned identifiers, not request inputs.
		for i, table := range []string{"strands", "revisions", "assets", "asset_versions", "contents", "request_results"} {
			e := observer.QueryRow(ctx, `
SELECT encode(sha256(convert_to(COALESCE(string_agg(h,',' ORDER BY h),''),'UTF8')),'hex')
FROM (SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') h
      FROM dot.`+table+` t WHERE repository_id=$1 AND strand_id=$2) scoped`, scopeArgs(s)...).Scan(&sum[i])
			if e != nil {
				t.Fatal(table, e)
			}
		}
		return sum
	}
	content := func(b []byte) *history.Content {
		return &history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
	}
	payload := func(b []byte) map[binding.Digest][]byte { return map[binding.Digest][]byte{binding.Hash(b): b} }
	submit := func(t *testing.T, s state, changes []InputChange, b map[binding.Digest][]byte) (Outcome, history.UUID, binding.Digest, error) {
		t.Helper()
		req, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		d, h := commitFixture(s.scope, owner.Principal, req, s.pin, s.manifest, changes, metadata)
		out, e := a.Commit(ctx, s.scope, d, metadata, h, b)
		return out, req, h, e
	}
	accept := func(t *testing.T, s *state, changes []InputChange, b map[binding.Digest][]byte, want int) {
		t.Helper()
		out, key, d, e := submit(t, *s, changes, b)
		if e != nil || out.Status != "ACCEPTED" || out.Accepted == nil || out.Accepted.Sequence != s.pin.Sequence+1 {
			t.Fatal("acceptance", out, e)
		}
		s.pin = *out.Accepted
		s.manifest, e = reader.Snapshot(ctx, s.scope, s.pin)
		if e != nil || len(s.manifest) != want {
			t.Fatal("manifest size", len(s.manifest), want, e)
		}
		got, e := a.Result(ctx, s.scope, owner.Principal, key)
		if e != nil || got.Status != "ACCEPTED" || got.Accepted == nil || *got.Accepted != s.pin || got.Digest == nil || *got.Digest != d {
			t.Fatal("exact accepted result", got, e)
		}
	}
	reject := func(t *testing.T, s state, change InputChange, b []byte) {
		t.Helper()
		before := digestRows(t, s.scope)
		out, key, _, e := submit(t, s, []InputChange{change}, payload(b))
		if !errors.Is(e, history.ErrLimit) || out.Status != "" || out.Accepted != nil || digestRows(t, s.scope) != before {
			t.Fatal("limit overflow mutated accepted state", out, e)
		}
		got, e := a.Result(ctx, s.scope, owner.Principal, key)
		if e != nil || got.Status != "UNKNOWN" || got.Accepted != nil {
			t.Fatal("rejected key must have no terminal", got, e)
		}
		after, e := reader.Snapshot(ctx, s.scope, s.pin)
		if e != nil || !maps.Equal(after, s.manifest) {
			t.Fatal("original manifest changed", e)
		}
	}
	verify := func(t *testing.T, s state) {
		t.Helper()
		if e := reader.Verify(ctx, s.scope); e != nil {
			t.Fatal(e)
		}
		t.Logf("scope=%s exact_pin=%s verified", wireUUID(s.scope.Strand), wireUUID(s.pin.ID))
	}
	t.Run("L04-exact-live-assets", func(t *testing.T) {
		s := fresh(t, "e5-live-assets")
		empty := []byte{}
		c := content(empty)
		const exact = 10_000
		// Flat paths avoid the independent 100,000 physical-entry boundary.
		// 500 changes per request stay below the already proven L07 limit.
		for start := 0; start < exact; start += 500 {
			changes := make([]InputChange, 500)
			for i := range changes {
				changes[i] = InputChange{Path: fmt.Sprintf("f%05d", start+i), Operation: 1, New: c}
			}
			accept(t, &s, changes, payload(empty), start+len(changes))
		}
		for i := 0; i < exact; i++ {
			got, ok := s.manifest[fmt.Sprintf("f%05d", i)]
			if !ok || got.Content != *c {
				t.Fatal("missing exact asset", i)
			}
		}
		exactState := s
		replacement := InputChange{Path: "replacement", Operation: 1, New: c}
		reject(t, s, replacement, empty)
		del := s.manifest["f00000"]
		accept(t, &s, []InputChange{{Path: "f00000", Operation: 3, Old: &del}}, nil, exact-1)
		accept(t, &s, []InputChange{replacement}, payload(empty), exact)
		if _, ok := s.manifest["f00000"]; ok || s.manifest["replacement"].Content != *c {
			t.Fatal("capacity was not correctly reused")
		}
		old, e := reader.Snapshot(ctx, s.scope, exactState.pin)
		if e != nil || !maps.Equal(old, exactState.manifest) {
			t.Fatal("exact historical manifest changed", e)
		}
		verify(t, s)
		t.Log("E5D_L04 live_assets=10000 excess=10001_refused original_manifest_and_rows_unchanged=true legal_delete_add=true")
	})
	t.Run("L05-exact-live-logical-bytes", func(t *testing.T) {
		s := fresh(t, "e5-live-logical-bytes")
		body := bytes.Repeat([]byte{0xa5}, 16*1024*1024)
		c := content(body)
		const exact = 256 * 1024 * 1024
		// Sixteen paths share a real content blob, but each independently
		// counts towards logical size. One upload, fifteen scoped reuses;
		// two additions per transaction stay below L07/L08.
		const paths = 16
		for start := 0; start < paths; start += 2 {
			var b map[binding.Digest][]byte
			if start == 0 {
				b = payload(body)
			}
			accept(t, &s, []InputChange{
				{Path: fmt.Sprintf("f%02d", start), Operation: 1, New: c},
				{Path: fmt.Sprintf("f%02d", start+1), Operation: 1, New: c},
			}, b, start+2)
		}
		u := []byte{0x01}
		reject(t, s, InputChange{Path: "overflow", Operation: 1, New: content(u)}, u)
		var total uint64
		for i := 0; i < paths; i++ {
			path := fmt.Sprintf("f%02d", i)
			entry, b, e := reader.ReadPath(ctx, s.scope, s.pin, path)
			if e != nil || entry != s.manifest[path] || entry.Content != *c || !bytes.Equal(b, body) {
				t.Fatal("exact logical bytes mismatch", path, e)
			}
			total += uint64(len(b))
		}
		if total != exact {
			t.Fatal("logical byte total", total, exact)
		}
		var n, physical int64
		if e := observer.QueryRow(ctx, `SELECT count(*),COALESCE(sum(byte_length),0) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2`, scopeArgs(s.scope)...).Scan(&n, &physical); e != nil || n != 1 || physical != int64(len(body)) {
			t.Fatal("expected scoped deduplication", n, physical, e)
		}
		verify(t, s)
		t.Log("E5D_L05 live_logical_bytes=268435456 excess=268435457_refused complete_exact_payloads=true original_manifest_and_rows_unchanged=true")
	})
}
