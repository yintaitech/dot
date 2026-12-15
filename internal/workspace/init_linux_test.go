//go:build linux

package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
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
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	scan, err := registeredScan(ctx, reg, live)
	if err != nil || len(scan.Changes) != 1 || scan.Changes[0] != (ScanChange{"existing", 1}) {
		t.Fatal(scan, err)
	}
}
