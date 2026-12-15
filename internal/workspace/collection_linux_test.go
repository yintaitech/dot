//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

func TestCollectionPinnedResume(t *testing.T) {
	h, _, _, _ := checkoutHostFixture(t)
	_, parent := fixtureRoot(t)
	h.WorkspaceParent = parent.path
	h.WorkspaceParentID = parent.id
	path := filepath.Join(parent.path, "customers")
	ctx := context.Background()
	a, b, newMember := testUUID(30), testUUID(31), testUUID(32)
	pins := []wire.CatalogStrand{{RepositoryID: testUUID(1), RepositoryName: "customers", StrandID: a, Name: "same", RevisionID: testUUID(40), Sequence: "1", Role: "admin"}, {RepositoryID: testUUID(1), RepositoryName: "customers", StrandID: b, Name: "same", RevisionID: testUUID(41), Sequence: "1", Role: "admin"}}
	sequences := map[string]uint64{testUUID(40): 1, testUUID(41): 1, testUUID(42): 2, testUUID(43): 1}
	fetch := func(_ context.Context, _ CheckoutHost, _ string, repo, name string) (wire.CatalogResult, error) {
		if repo != "" && repo != testUUID(1) {
			t.Fatal(repo)
		}
		if name != "" && name != "customers" {
			t.Fatal(name)
		}
		return wire.CatalogResult{Repository: &wire.CatalogRepository{RepositoryID: testUUID(1), Name: "customers", Role: "admin"}, Strands: append([]wire.CatalogStrand{}, pins...)}, nil
	}
	calls := []string{}
	halted := true
	materialize := func(ctx context.Context, h CheckoutHost, q CheckoutSelection) (CheckoutResult, error) {
		calls = append(calls, q.Revision)
		// Stop after a real registered/materializing child.
		limit := -1
		if halted && q.Strand == b {
			limit = 1
		}
		return checkoutSelected(ctx, h, q, func(_ context.Context, _ sshtransport.Profile, _ string, r wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
			if r.RevisionID != q.Revision {
				t.Fatal("repinned", r)
			}
			repo, _ := history.ParseUUID(q.Repository)
			strand, _ := history.ParseUUID(q.Strand)
			rev, _ := history.ParseUUID(q.Revision)
			asset, _ := history.ParseUUID(testUUID(50))
			version, _ := history.ParseUUID(testUUID(51))
			data := []byte(q.Strand + "/" + q.Revision)
			digest := binding.Hash(data)
			entries := map[string]history.Entry{"nested/fact": {Asset: asset, Version: version, Content: history.Content{Digest: digest, Length: uint64(len(data))}}}
			seq := sequences[q.Revision]
			md, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, seq, entries)
			if e != nil {
				t.Fatal(e)
			}
			return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: rev, Sequence: seq, Entries: entries, Digest: md}, Contents: map[binding.Digest][]byte{digest: data}}, nil
		}, limit, true, false)
	}
	r, e := syncCollection(ctx, h, path, "", "customers", true, fetch, materialize)
	if e == nil || r.State != "INCOMPLETE" {
		t.Fatal(r, e)
	}
	if stat, found, err := CollectionStatus(ctx, h.RegistryPath, h.RegistryID, path); err == nil || !found || stat.State == "READY" {
		t.Fatal(stat, found, err)
	}
	// Fresh catalog advances while old collection is incomplete.
	halted = false
	pins[1].RevisionID = testUUID(42)
	pins[1].Sequence = "2"
	pins = append(pins, wire.CatalogStrand{RepositoryID: testUUID(1), RepositoryName: "customers", StrandID: newMember, Name: "new", RevisionID: testUUID(43), Sequence: "1", Role: "admin"})
	r, e = syncCollection(ctx, h, path, "", "", false, fetch, materialize)
	if !errors.Is(e, ErrUnsafe) || r.State != "STALE" || len(r.Members) != 2 || r.Members[1].Current != testUUID(41) {
		t.Fatal(r, e, calls)
	}
	if got := calls[len(calls)-1]; got != testUUID(41) {
		t.Fatal("silent repin", got)
	}
	r, e = syncCollection(ctx, h, path, "", "", false, fetch, materialize)
	if e != nil || r.State != "READY" || r.Updated != 2 || r.Skipped != 1 || len(r.Members) != 3 {
		t.Fatal(r, e, calls)
	}
	for i, p := range pins {
		got, e := os.ReadFile(filepath.Join(path, p.StrandID, "nested/fact"))
		if e != nil || string(got) != p.StrandID+"/"+p.RevisionID || r.Members[i].Current != p.RevisionID {
			t.Fatal(i, string(got), e)
		}
	}
	before := len(calls)
	r, e = syncCollection(ctx, h, path, "", "", false, fetch, materialize)
	if e != nil || r.Skipped != 3 || r.Updated != 0 || len(calls) != before {
		t.Fatal(r, e, calls)
	}
	// Dirty member cannot be overwritten, even if server pin changes.
	target := filepath.Join(path, b, "nested/fact")
	if e = os.WriteFile(target, []byte("draft"), 0600); e != nil {
		t.Fatal(e)
	}
	r, e = syncCollection(ctx, h, path, "", "", false, fetch, materialize)
	if e == nil || r.State == "READY" {
		t.Fatal(r, e)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "draft" {
		t.Fatal(string(got))
	}
	if _, found, e := CollectionStatus(ctx, h.RegistryPath, h.RegistryID, path); !found || e == nil {
		t.Fatal(found, e)
	}
	// Restore exact bytes, resume same pinned plan.
	if e = os.WriteFile(target, []byte(b+"/"+pins[1].RevisionID), 0600); e != nil {
		t.Fatal(e)
	}
	r, e = syncCollection(ctx, h, path, "", "", false, fetch, materialize)
	if e != nil || r.State != "READY" || r.Skipped != 3 {
		t.Fatal(r, e)
	}
	// Unrelated path inside collection cannot be checked out.
	id, e := ObserveRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	hh := h
	hh.WorkspaceParent = path
	hh.WorkspaceParentID = id
	if _, e = materialize(ctx, hh, CheckoutSelection{Root: filepath.Join(path, "unexpected"), Repository: testUUID(1), Strand: b, Revision: pins[1].RevisionID}); e == nil {
		t.Fatal("unregistered collection child")
	}
	if _, _, e = CollectionStatus(ctx, h.RegistryPath, h.RegistryID, path); e != nil {
		t.Fatal(e)
	}
}
func TestCollectionPinsAndLegacyRegistry(t *testing.T) {
	old := []collectionPin{{testUUID(2), "same", testUUID(3), "1"}}
	for _, p := range [][]collectionPin{nil, {{testUUID(2), "same", testUUID(4), "1"}}, {{testUUID(2), "same", testUUID(3), "2"}}} {
		if _, e := comparePins(old, p); e == nil {
			t.Fatal("invalid ancestry", p)
		}
	}
	diff, e := comparePins(old, []collectionPin{{testUUID(2), "same", testUUID(4), strconv.Itoa(2)}})
	if e != nil || !diff {
		t.Fatal(diff, e)
	}
	raw, e := encodeRegistry(registryState{Version: 1, Entries: []registration{}})
	if e != nil || string(raw) != `{"version":1,"entries":[],"creating":null}` {
		t.Fatal(string(raw), e)
	}
}
