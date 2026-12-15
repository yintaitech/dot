//go:build linux

package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func TestUpdateOversizedIntentKeepsReadyAndRetry(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	scope := history.Scope{Repository: repo, Strand: strand}
	rule := updateFile(71, "tmp-*\n")
	data.Manifest.Entries[".dotignore"] = rule.Entry
	data.Contents[rule.Entry.Content.Digest] = rule.Bytes
	var err error
	data.Manifest.Digest, err = history.BaseDigest(scope, data.Manifest.Revision, data.Manifest.Sequence, data.Manifest.Entries)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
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
	frozen, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	const count = 60000
	suffix := strings.Repeat("x", 190)
	name := func(i int) string { return filepath.Join(live.path, fmt.Sprintf("tmp-%06d-%s", i, suffix)) }
	for i := 0; i < count; i++ {
		if err := os.WriteFile(name(i), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := map[string]store.File{".dotignore": rule, "nested/fact": updateFile(72, "updated")}
	entries := map[string]history.Entry{}
	for p, f := range target {
		entries[p] = f.Entry
	}
	pin, _ := history.ParseUUID(testUUID(60))
	digest, err := history.BaseDigest(scope, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); !errors.Is(err, history.ErrLimit) {
		t.Fatalf("expected intent limit: %v", err)
	}
	after, err := d.ReadRecord()
	if err != nil || string(after) != string(before) {
		t.Fatal("selected state changed", err)
	}
	if err := absentUpdatePath(d.root, "update"); err != nil {
		t.Fatal("unselected update stage leaked", err)
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := gens.List(".", 1)
	gens.Close()
	if err != nil || len(dirs) != 1 || dirs[0] != s.Base.Generation.ID {
		t.Fatal("unselected generation leaked", dirs, err)
	}
	if _, err := os.Stat(frozen.CandidatePath); err != nil {
		t.Fatal("old frozen package lost", err)
	}
	d.Close()
	observation, err := ObserveWorkspace(ctx, h.RegistryPath, h.RegistryID, live.path)
	if err != nil || observation.Dirty || observation.Phase != "READY" || observation.Revision != q.Revision {
		t.Fatal("status blocked after limit", observation, err)
	}
	for i := 0; i < count; i++ {
		if err := os.Remove(name(i)); err != nil {
			t.Fatal(err)
		}
	}
	d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); err != nil {
		t.Fatal("retry blocked", err)
	}
	if done, err := resumeUpdate(ctx, d, live, -1); err != nil || !done {
		t.Fatal(done, err)
	}
	if b, err := os.ReadFile(filepath.Join(live.path, "nested/fact")); err != nil || string(b) != "updated" {
		t.Fatal("wrong target", b, err)
	}
	t.Log("UPDATE_INTENT_LIMIT ready, status and retry verified")
}
