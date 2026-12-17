//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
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
		"nested":        updateFile(61, "converted"),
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

func TestUpdateCoordinatorPinAndDirtyRejection(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	calls := 0
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		calls++
		return data, nil
	}
	if _, err := checkoutSelected(ctx, h, q, fetch, -1, true, true); err == nil || calls != 0 {
		t.Fatal("update registered a new root", err, calls)
	}
	if _, err := checkoutSelected(ctx, h, q, fetch, -1, true, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(live.path, "nested/fact")
	if err := os.WriteFile(path, []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	q.Revision = ""
	if _, err := checkoutSelected(ctx, h, q, fetch, -1, true, true); !errors.Is(err, ErrUnsafe) || calls != 1 {
		t.Fatal("dirty update contacted authority", err, calls)
	}
	if err := os.WriteFile(path, []byte("verified bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	pin, _ := history.ParseUUID(testUUID(60))
	a := updateFile(61, "changed")
	b := updateFile(62, "new asset")
	entries := map[string]history.Entry{"nested/fact": a.Entry, "new": b.Entry}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	data = wire.SnapshotData{
		Manifest: wire.SnapshotManifest{Revision: pin, Sequence: 2, Entries: entries, Digest: digest},
		Contents: map[binding.Digest][]byte{a.Entry.Content.Digest: a.Bytes, b.Entry.Content.Digest: b.Bytes},
	}
	if _, err := checkoutSelected(ctx, h, q, fetch, 1, true, true); !errors.Is(err, ErrUnsafe) || calls != 2 {
		t.Fatal("expected interrupted update", err, calls)
	}
	got, err := checkoutSelected(ctx, h, q, fetch, -1, true, true)
	if err != nil || got.Revision != uuidText(pin) || got.AlreadyUpToDate || calls != 2 {
		t.Fatal("update repinned after interruption", got, err, calls)
	}
	got, err = checkoutSelected(ctx, h, q, fetch, -1, true, true)
	if err != nil || got.Revision != uuidText(pin) || !got.AlreadyUpToDate || calls != 3 {
		t.Fatal("clean same-head update failed", got, err, calls)
	}
}

func TestUpdateRetiresReviewAtDurableIntent(t *testing.T) {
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
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	view, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	pin, _ := history.ParseUUID(testUUID(60))
	target := map[string]store.File{"nested/fact": updateFile(61, "next")}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	entries := map[string]history.Entry{"nested/fact": target["nested/fact"].Entry}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); err != nil {
		t.Fatal(err)
	}
	s, err = loadSelectedState(d)
	if err != nil || s.Phase != "MATERIALIZING" || s.Package != nil {
		t.Fatal(s, err)
	}
	if _, err := os.Stat(view.CandidatePath); err != nil {
		t.Fatal("retired package lost before READY", err)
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
	if _, err := os.Stat(view.CandidatePath); !os.IsNotExist(err) {
		t.Fatal("retired review retained after cleanup", err)
	}
}

func TestUpdateRetiredReviewCorruptionBlocksResume(t *testing.T) {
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
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	v, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	pin, _ := history.ParseUUID(testUUID(60))
	target := map[string]store.File{"nested/fact": updateFile(61, "next")}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	entries := map[string]history.Entry{"nested/fact": target["nested/fact"].Entry}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); err != nil {
		t.Fatal(err)
	}
	// Simulate corruption of the retired protected view, not an edit
	// to the live tree. The exact journal remains selected.
	if err := os.WriteFile(filepath.Join(v.CandidatePath, "nested/fact"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeUpdate(ctx, d, live, -1); err == nil || done {
		t.Fatal("corrupt review allowed update", done, err)
	}
	got, err := os.ReadFile(filepath.Join(live.path, "nested/fact"))
	if err != nil || string(got) != "verified bytes" {
		t.Fatal("live bytes changed", got, err)
	}
	s, err = loadSelectedState(d)
	if err != nil || s.Phase != "MATERIALIZING" || s.Package != nil ||
		s.UpdateCursor == nil || *s.UpdateCursor != "0" {
		t.Fatal(s, err)
	}
}
