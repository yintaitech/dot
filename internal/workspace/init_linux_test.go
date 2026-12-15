//go:build linux

package workspace

import (
	"bytes"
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

func TestInitExistingGenesisPreservesBytes(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	q.Revision = ""
	p := filepath.Join(live.path, "existing")
	b := []byte{0, 255, 10}
	if err := os.WriteFile(p, b, 0640); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	if _, err := initExisting(ctx, h, q, fetch); err == nil {
		t.Fatal("non-Genesis adopted")
	}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	pin, _ := history.ParseUUID(testUUID(5))
	m := map[string]history.Entry{}
	d, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 0, m)
	if err != nil {
		t.Fatal(err)
	}
	data = wire.SnapshotData{
		Manifest: wire.SnapshotManifest{Revision: pin, Entries: m, Digest: d},
		Contents: map[binding.Digest][]byte{},
	}
	got, err := initExisting(ctx, h, q, fetch)
	if err != nil || got.Sequence != 0 || got.Count != 0 {
		t.Fatal(got, err)
	}
	after, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(after, b) {
		t.Fatal("live bytes modified", err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0640 {
		t.Fatal("live mode modified", err)
	}
	observation, err := ObserveWorkspace(ctx, h.RegistryPath, h.RegistryID, live.path)
	if err != nil || !observation.Dirty || len(observation.Changes) != 1 || observation.Changes[0].Operation != "ADD" || observation.Changes[0].Old != nil || observation.Changes[0].New.Digest != digestText(b) {
		t.Fatal(observation, err)
	}
	slot, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	payload, err := slot.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	selected, err := decodeState(payload)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := readyScan(ctx, slot, live, selected.Workspace)
	if err != nil || len(scan.Changes) != 1 || scan.Changes[0] != (ScanChange{"existing", 1}) {
		t.Fatal(scan, err)
	}
}

// Establish the exact durable reservation first, then stage the same
// empty Genesis generation to exercise the reopen path without a refetch.
func TestInitResumeCapacityAndPartialArtifacts(t *testing.T) {
	for _, variant := range []string{"quota", "partial-manifest", "complete-directory"} {
		t.Run(variant, func(t *testing.T) {
			h, q, live, _ := checkoutHostFixture(t)
			q.Revision = ""
			ctx := context.Background()
			path := filepath.Join(live.path, "existing")
			original := []byte{0, 255, 10}
			if err := os.WriteFile(path, original, 0640); err != nil {
				t.Fatal(err)
			}
			authority, err := h.Profile.Binding()
			if err != nil {
				t.Fatal(err)
			}
			s := stateRecord{
				Version: 1, Workspace: testUUID(81), RootPath: live.path, Root: rootRecord(live.id),
				Repository: q.Repository, Strand: q.Strand, Principal: h.Profile.PrincipalID,
				Authority: authority, Profile: h.ProfileName, Phase: "INITIALIZING", Carry: []string{},
			}
			repo, _ := history.ParseUUID(q.Repository)
			strand, _ := history.ParseUUID(q.Strand)
			pin, _ := history.ParseUUID(testUUID(5))
			digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 0, map[string]history.Entry{})
			if err != nil {
				t.Fatal(err)
			}
			s.InitTarget, _, err = prepareBase(s, pin, 0, digest, map[string]store.File{})
			if err != nil {
				t.Fatal(err)
			}
			reg, err := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			if err = reserveV2Existing(ctx, reg, live, s, nil); err != nil {
				t.Fatal(err)
			}
			unlock, err := reg.claimLock(s.Workspace)
			if err != nil {
				t.Fatal(err)
			}
			_, err = finishV2Registration(ctx, reg, live, s)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			reg.Close()
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			selected, err := d.ReadRecord()
			if err != nil {
				t.Fatal(err)
			}
			parent, err := openChild(d.root, "generations")
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			g, err := mkdirGeneration(parent, s.InitTarget.Generation.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			tree, err := mkdirGeneration(g, "files")
			if err != nil {
				t.Fatal(err)
			}
			if err := syncDir(tree); err != nil {
				t.Fatal(err)
			}
			tree.Close()
			if err := syncDir(g); err != nil {
				t.Fatal(err)
			}
			if err := syncDir(parent); err != nil {
				t.Fatal(err)
			}
			manifest := filepath.Join(g.path, "manifest")
			orphan := filepath.Join(d.root.path, "state-tmp-test-init-quota")
			if variant == "quota" {
				f, err := os.OpenFile(orphan, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.Truncate(int64(protectedQuotaBytes)); err != nil {
					f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "partial-manifest" {
				if err := os.WriteFile(manifest, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			d.Close()
			fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
				t.Fatal("reserved Genesis must not be refetched")
				return wire.SnapshotData{}, ErrUnsafe
			}
			checkLive := func() {
				t.Helper()
				b, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(b, original) {
					t.Fatal("live data modified", b, err)
				}
				st, err := os.Stat(path)
				if err != nil || st.Mode().Perm() != 0640 {
					t.Fatal("live mode modified", err)
				}
			}
			got, err := initExisting(ctx, h, q, fetch)
			checkLive()
			if variant == "complete-directory" {
				if err != nil || got.Workspace != s.Workspace || got.Revision != s.InitTarget.Revision || got.Count != 0 {
					t.Fatal(got, err)
				}
				return
			}
			if variant == "quota" {
				if !errors.Is(err, history.ErrLimit) {
					t.Fatal("reopen bypassed quota", err)
				}
				if st, err := os.Stat(orphan); err != nil || st.Size() != int64(protectedQuotaBytes) {
					t.Fatal("overquota evidence lost", err)
				}
				if _, err := os.Stat(manifest); !os.IsNotExist(err) {
					t.Fatal("manifest written despite preflight failure", err)
				}
			} else {
				if !errors.Is(err, history.ErrIntegrity) {
					t.Fatal("partial manifest adopted", err)
				}
				if b, err := os.ReadFile(manifest); err != nil || string(b) != "{" {
					t.Fatal("partial evidence overwritten", b, err)
				}
			}
			reopened, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if b, err := reopened.ReadRecord(); err != nil || !bytes.Equal(b, selected) {
				t.Fatal("selected reservation changed", err)
			}
			reopened.Close()
			if variant == "quota" {
				// Explicit fixture operator releases only its own synthetic
				// orphan; normal recovery never deletes it automatically.
				if err := os.Remove(orphan); err != nil {
					t.Fatal(err)
				}
				got, err := initExisting(ctx, h, q, fetch)
				if err != nil || got.Workspace != s.Workspace || got.Revision != s.InitTarget.Revision {
					t.Fatal("original reservation not recovered", got, err)
				}
				checkLive()
			}
		})
	}
}
