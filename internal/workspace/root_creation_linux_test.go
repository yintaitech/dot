//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

func TestCheckoutCreatesReservedRoot(t *testing.T) {
	h, q, _, data := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	q.Root = filepath.Join(parentPath, "new-root")
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	got, err := checkoutInitial(context.Background(), h, q, fetch, -1)
	if err != nil || got.Count != 1 {
		t.Fatal(got, err)
	}
	b, err := os.ReadFile(filepath.Join(q.Root, "nested/fact"))
	if err != nil || string(b) != "verified bytes" {
		t.Fatal(b, err)
	}
}

func TestRootCreationResumeAfterRename(t *testing.T) {
	h, q, _, data := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	q.Root = filepath.Join(parentPath, "new-root")
	binding, err := h.Profile.Binding()
	if err != nil {
		t.Fatal(err)
	}
	d, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, _, err := loadRegistry(d)
	if err != nil {
		t.Fatal(err)
	}
	id := testUUID(81)
	s.Creating = &rootCreation{
		Workspace: id, Path: q.Root, Parent: rootRecord(parent.id),
		Repository: q.Repository, Strand: q.Strand, Revision: q.Revision,
		Principal: h.Profile.PrincipalID, Authority: binding, Profile: h.ProfileName,
	}
	raw, err := encodeRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceRecord(raw); err != nil {
		t.Fatal(err)
	}
	staged, err := mkdirGeneration(d.root, "root-"+id)
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	rootID := rootRecord(staged.id)
	s.Creating.Staged = &rootID
	raw, err = encodeRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceRecord(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged.path, q.Root); err != nil {
		t.Fatal(err)
	}
	d.Close()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	got, err := checkoutInitial(context.Background(), h, q, fetch, -1)
	if err != nil || got.Workspace != id {
		t.Fatal(got, err)
	}
}
