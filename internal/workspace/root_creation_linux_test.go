//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/yintaitech/dot/internal/registrydb"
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
	d, err := openRegistryV2(context.Background(), h.RegistryPath, h.RegistryID)
	if err != nil {
		t.Fatal(err)
	}
	id := testUUID(81)
	wid, err := registryUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	reservation := rootCreation{Workspace: id, Path: q.Root, Parent: rootRecord(parent.id), Repository: q.Repository, Strand: q.Strand, Revision: q.Revision, Principal: h.Profile.PrincipalID, Authority: binding, Profile: h.ProfileName}
	raw, err := json.Marshal(reservation)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.db.Write(context.Background(), func(tx *sql.Tx) error {
		return registrydb.ReserveClaims(context.Background(), tx, []registrydb.Claim{{Path: q.Root, Workspace: wid, Phase: "CREATING", Body: raw}})
	}); err != nil {
		t.Fatal(err)
	}
	staged, err := mkdirGeneration(d.root, "root-"+id)
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	rootID := rootRecord(staged.id)
	reservation.Staged = &rootID
	raw, err = json.Marshal(reservation)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.db.Write(context.Background(), func(tx *sql.Tx) error {
		if e := bindRegistryPhysical(context.Background(), tx, q.Root, "staged", rootID); e != nil {
			return e
		}
		return registrydb.ConvertClaim(context.Background(), tx, q.Root, wid, "CREATING", "CREATING", raw)
	}); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(staged.path, q.Root); err != nil {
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
