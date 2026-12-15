//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func TestUpdateTransactionRollForward(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pin, _ := history.ParseUUID(testUUID(60))
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	target := map[string]store.File{
		"nested": updateFile(61, "converted"),
		"new/deep/file": updateFile(62, "added"),
	}
	entries := map[string]history.Entry{}
	for p, f := range target {
		entries[p] = f.Entry
	}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeUpdate(ctx, d, live, 2); err != nil || done {
		t.Fatal(done, err)
	}
	d.Close()
	d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if done, err := resumeUpdate(ctx, d, live, -1); err != nil || !done {
		t.Fatal(done, err)
	}
	for path, f := range target {
		b, err := os.ReadFile(filepath.Join(live.path, path))
		if err != nil || string(b) != string(f.Bytes) {
			t.Fatal(path, b, err)
		}
	}
	raw, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Base.Revision != uuidText(pin) || s.UpdateCursor != nil || s.Cleanup != nil {
		t.Fatal(s, err)
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		t.Fatal(err)
	}
	defer gens.Close()
	names, err := gens.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
		t.Fatal(names, err)
	}
	if err := absentUpdatePath(d.root, "update"); err != nil {
		t.Fatal(err)
	}
	if err := absentUpdatePath(d.root, "checkout"); err != nil {
		t.Fatal(err)
	}
	// A second transition uses only the new selected baseline.
	back := snapshot.Manifest
	original := map[string]store.File{}
	for p, e := range back.Entries {
		original[p] = store.File{Entry: e, Bytes: snapshot.Contents[e.Content.Digest]}
	}
	if err := beginUpdate(ctx, d, live, back.Revision, back.Sequence, back.Digest, original); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeUpdate(ctx, d, live, -1); err != nil || !done {
		t.Fatal(done, err)
	}
}
