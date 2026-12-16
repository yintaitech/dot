package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// Python-generated canonical prefix is setup, not a claimed sequence of
// actual accepting CLI requests. The overflow attempt uses real Authority.
func TestPostgresE5HistoryCapacity(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" || os.Getenv("DOT_E5_HISTORY_CAPACITY") != "1" {
		t.Skip("opt-in disposable history maximum")
	}
	for _, tc := range []struct {
		name, file                     string
		revisions, transitions, assets uint64
	}{
		{"L12", "/tmp/e5-revisions.json", 100000, 100000, 1},
		{"L13", "/tmp/e5-transitions.json", 2000, 1000000, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			raw, e := os.ReadFile(tc.file)
			if e != nil {
				t.Fatal(e)
			}
			var s struct {
				Repository, Strand, Revision string
				Revisions, Transitions       uint64
				LiveAssets                   uint64 `json:"live_assets"`
				Checkpoints                  []struct {
					Sequence                       uint64
					Revision, Request, Transaction string
					InputDigest                    string `json:"input_digest"`
				}
				Manifest map[string]struct {
					Asset, Version, SHA256 string
					Size                   uint64
				}
			}
			if e = json.Unmarshal(raw, &s); e != nil || s.Revisions != tc.revisions || s.Transitions != tc.transitions || s.LiveAssets != tc.assets || uint64(len(s.Manifest)) != tc.assets || len(s.Checkpoints) != 3 {
				t.Fatal("fixture envelope", e)
			}
			parse := func(v string) history.UUID {
				id, e := history.ParseUUID(v)
				if e != nil {
					t.Fatal(e)
				}
				return id
			}
			scope := history.Scope{Repository: parse(s.Repository), Strand: parse(s.Strand)}
			owner := Actor{Principal: fixtureID(3)}
			conn := fixtureRuntime(t, ctx)
			observer, e := pgx.Connect(ctx, fixtureDSN)
			if e != nil {
				t.Fatal(e)
			}
			defer observer.Close(context.Background())
			a := Authority{Conn: conn, Actor: owner}
			r := Reader{Conn: conn}
			pin := Pin{ID: parse(s.Revision), Sequence: tc.revisions}
			var revisionCount, transitionCount, assetCount uint64
			e = observer.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
			(SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
			(SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(scope)...).Scan(&revisionCount, &transitionCount, &assetCount)
			if e != nil || revisionCount != tc.revisions+1 || transitionCount != tc.transitions || assetCount != tc.assets {
				t.Fatal("exact authoritative counts", revisionCount, transitionCount, assetCount, e)
			}
			if e = r.Verify(ctx, scope); e != nil {
				t.Fatal("full prefix verify", e)
			}
			manifest, e := r.Snapshot(ctx, scope, pin)
			if e != nil || len(manifest) != len(s.Manifest) {
				t.Fatal("head manifest", e)
			}
			var path string
			for p, w := range s.Manifest {
				g, ok := manifest[p]
				if !ok || g.Asset != parse(w.Asset) || g.Version != parse(w.Version) || hex.EncodeToString(g.Content.Digest[:]) != w.SHA256 || g.Content.Length != w.Size {
					t.Fatal("head manifest identity", p)
				}
				if path == "" || p < path {
					path = p
				}
			}
			digestRows := func() [6]string {
				t.Helper()
				var sums [6]string
				for i, table := range []string{"strands", "revisions", "assets", "asset_versions", "contents", "request_results"} {
					e := observer.QueryRow(ctx, `SELECT encode(sha256(convert_to(COALESCE(string_agg(h,',' ORDER BY h),''),'UTF8')),'hex')
					FROM (SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') h FROM dot.`+table+` t WHERE repository_id=$1 AND strand_id=$2) scoped`, scopeArgs(scope)...).Scan(&sums[i])
					if e != nil {
						t.Fatal(table, e)
					}
				}
				return sums
			}
			before := digestRows()
			receipts := make([]Outcome, len(s.Checkpoints))
			for i, c := range s.Checkpoints {
				expectedSeq := []uint64{1, tc.revisions / 2, tc.revisions}[i]
				if c.Sequence != expectedSeq {
					t.Fatal("checkpoint order", c.Sequence)
				}
				p := Pin{ID: parse(c.Revision), Sequence: c.Sequence}
				receipt, e := a.Result(ctx, scope, owner.Principal, parse(c.Request))
				if e != nil || receipt.Status != "ACCEPTED" || receipt.Accepted == nil || *receipt.Accepted != p || receipt.Transaction == nil || *receipt.Transaction != parse(c.Transaction) || receipt.Digest == nil || hex.EncodeToString(receipt.Digest[:]) != c.InputDigest {
					t.Fatal("original receipt", receipt, e)
				}
				receipts[i] = receipt
				_, b, e := r.ReadPath(ctx, scope, p, path)
				want := "a"
				if c.Sequence%2 == 0 {
					want = "b"
				}
				if e != nil || string(b) != want {
					t.Fatal("historical byte mismatch", p.Sequence, b, e)
				}
			}
			req, e := history.AllocateUUID()
			if e != nil {
				t.Fatal(e)
			}
			old := manifest[path]
			body := []byte("otherwise valid extra transition")
			content := history.Content{Digest: binding.Hash(body), Length: uint64(len(body))}
			meta := binding.Metadata([]byte("E5 exact history boundary +1"), nil)
			d, h := commitFixture(scope, owner.Principal, req, pin, manifest, []InputChange{{Path: path, Operation: 2, Old: &old, New: &content}}, meta)
			out, e := a.Commit(ctx, scope, d, meta, h, map[binding.Digest][]byte{content.Digest: body})
			if !errors.Is(e, history.ErrLimit) || out.Status != "" || out.Accepted != nil {
				t.Fatal("overflow wasn't rejected", out, e)
			}
			unknown, e := a.Result(ctx, scope, owner.Principal, req)
			if e != nil || unknown.Status != "UNKNOWN" {
				t.Fatal("new overflow key acquired a terminal", unknown, e)
			}
			for i, c := range s.Checkpoints {
				old, e := a.Result(ctx, scope, owner.Principal, parse(c.Request))
				if e != nil || !reflect.DeepEqual(old, receipts[i]) {
					t.Fatal("old result changed", e)
				}
				resolved, e := a.Resolve(ctx, scope, owner.Principal, parse(c.Request))
				if e != nil || !reflect.DeepEqual(resolved, old) {
					t.Fatal("old resolve changed", e)
				}
			}
			after, e := r.Snapshot(ctx, scope, pin)
			if e != nil || !maps.Equal(after, manifest) || digestRows() != before {
				t.Fatal("overflow mutated prefix or result", e)
			}
			t.Logf("E5D_%s revisions=%d transitions=%d assets=%d extra_change_refused=true original_pins_and_receipts=true exact_rows_unchanged=true", tc.name, tc.revisions, tc.transitions, tc.assets)
		})
	}
}
