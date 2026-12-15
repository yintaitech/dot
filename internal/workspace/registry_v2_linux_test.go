//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryV2ExplicitInitialization(t *testing.T) {
	ctx := context.Background()
	path, root := fixtureRoot(t)
	if v, e := openRegistryV2(ctx, path, root.id); e == nil {
		v.Close()
		t.Fatal("missing database recreated")
	}
	if e := InitializeRegistryV2(ctx, path, root.id); e != nil {
		t.Fatal(e)
	}
	v, e := openRegistryV2(ctx, path, root.id)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyV2Associations(ctx, v); e != nil {
		t.Fatal(e)
	}
	v.Close()
	if e := InitializeRegistryV2(ctx, path, root.id); e == nil {
		t.Fatal("reinitialized existing registry")
	}
}
func TestRegistryV2RejectLegacy(t *testing.T) {
	path, root := fixtureRoot(t)
	old := filepath.Join(path, "state")
	if e := os.WriteFile(old, []byte("legacy"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := InitializeRegistryV2(context.Background(), path, root.id); e == nil {
		t.Fatal("legacy silently replaced")
	}
	got, e := os.ReadFile(old)
	if e != nil || string(got) != "legacy" {
		t.Fatal(string(got), e)
	}
}

// Real root/slot publication (not a model or capacity fixture); one
// incomplete registration does not globally obstruct another workspace.
func TestRegistryV2DisjointClaimProgress(t *testing.T) {
	ctx := context.Background()
	h, q, live, _ := checkoutHostFixture(t)
	path, root := fixtureRoot(t)
	if e := InitializeRegistryV2(ctx, path, root.id); e != nil {
		t.Fatal(e)
	}
	h.RegistryPath, h.RegistryID = path, root.id
	v, e := openRegistryV2(ctx, path, root.id)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	binding, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	initial := stateRecord{Version: 1, Workspace: testUUID(81), RootPath: live.path, Root: rootRecord(live.id), Repository: q.Repository, Strand: q.Strand, Principal: h.Profile.PrincipalID, Authority: binding, Profile: h.ProfileName, Phase: "INITIALIZING", Carry: []string{}}
	if e = reserveV2Existing(ctx, v, live, initial, &q.Revision); e != nil {
		t.Fatal(e)
	}
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	q2 := q
	q2.Root = filepath.Join(parentPath, "created")
	got, e := openV2CheckoutRoot(ctx, v, h, q2, binding)
	if e != nil {
		t.Fatal(e)
	}
	got.Close()
	r, found, e := v.lookup(ctx, q2.Root, false)
	if e != nil || !found || r.Slot == nil {
		t.Fatal(r, found, e)
	}
	reserved, found, e := v.lookup(ctx, live.path, false)
	if e != nil || !found || reserved.Initial == nil {
		t.Fatal(reserved, found, e)
	}
	unlock, e := v.claimLock(initial.Workspace)
	if e != nil {
		t.Fatal(e)
	}
	_, e = finishV2Registration(ctx, v, live, initial)
	unlock()
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyV2Associations(ctx, v); e != nil {
		t.Fatal(e)
	}
}

func TestRegistryV2RejectAliasedDatabaseAndSidecars(t *testing.T) {
	ctx := context.Background()
	path, root := fixtureRoot(t)
	if e := InitializeRegistryV2(ctx, path, root.id); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(path, "alias")
	if e := os.Link(filepath.Join(path, registryDatabaseName), alias); e != nil {
		t.Fatal(e)
	}
	if v, e := openRegistryV2(ctx, path, root.id); e == nil {
		v.Close()
		t.Fatal("hardlinked database accepted")
	}
	if e := os.Remove(alias); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(path, "target")
	if e := os.WriteFile(target, []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, filepath.Join(path, registryDatabaseName+"-wal")); e != nil {
		t.Fatal(e)
	}
	if v, e := openRegistryV2(ctx, path, root.id); e == nil {
		v.Close()
		t.Fatal("symlinked WAL accepted")
	}
	if raw, e := os.ReadFile(target); e != nil || string(raw) != "preserve" {
		t.Fatal("foreign file changed", raw, e)
	}
}
