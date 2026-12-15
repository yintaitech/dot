package store

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/history"
)

// Independent Python setup is not an accepting CLI run. Validate every
// manifest ID, digest and length, and the full historical content prefix via
// the ordinary nonowner reader on disposable PG before measuring anything.
//
//go:embed testdata/e4_fixture_smoke.json
var e4FixtureSummary []byte

func TestPostgresE4Fixture(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable E4 fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var s struct {
		Repository, Strand, Revision string
		Revisions                    uint64
		Transitions                  int64
		Manifest                     map[string]struct {
			Asset, Version, SHA256 string
			Size                   uint64
		}
	}
	if err := json.Unmarshal(e4FixtureSummary, &s); err != nil {
		t.Fatal(err)
	}
	parse := func(v string) history.UUID {
		id, e := history.ParseUUID(v)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	scope := history.Scope{Repository: parse(s.Repository), Strand: parse(s.Strand)}
	c := fixtureRuntime(t, ctx)
	r := Reader{Conn: c}
	if err := r.Verify(ctx, scope); err != nil {
		t.Fatal(err)
	}
	actual, err := r.Snapshot(ctx, scope, Pin{ID: parse(s.Revision), Sequence: s.Revisions})
	if err != nil {
		t.Fatal(err)
	}
	if len(actual) != len(s.Manifest) {
		t.Fatal("manifest count", len(actual), len(s.Manifest))
	}
	for path, want := range s.Manifest {
		got, ok := actual[path]
		if !ok || got.Asset != parse(want.Asset) || got.Version != parse(want.Version) || hex.EncodeToString(got.Content.Digest[:]) != want.SHA256 || got.Content.Length != want.Size {
			t.Fatalf("manifest mismatch %q", path)
		}
	}
	var n int64
	if err = c.QueryRow(ctx, "SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&n); err != nil || n != s.Transitions {
		t.Fatal(n, s.Transitions, err)
	}
	t.Logf("E4_FIXTURE_VERIFIED revisions=%d assets=%d transitions=%d", s.Revisions, len(actual), n)
}
