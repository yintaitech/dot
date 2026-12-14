//go:build linux

package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func TestStageInitialBase(t *testing.T) {
	_, reg := registryFixture(t)
	_, live := fixtureRoot(t)
	authority := "v1:" + testUUID(11) + ":" + testUUID(12) + ":" + strings.Repeat("a", 64)
	id, err := registerExistingEmpty(reg, live, testUUID(1), testUUID(2), testUUID(3), authority, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	slot, err := openChild(reg.root, "workspaces/"+id)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	d, err := LockRecords(slot.path, slot.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	raw, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	s, err := decodeState(raw)
	if err != nil {
		t.Fatal(err)
	}
	asset, _ := history.ParseUUID(testUUID(20))
	version, _ := history.ParseUUID(testUUID(21))
	pin, _ := history.ParseUUID(testUUID(22))
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	data := []byte{0, 255, 10}
	e := history.Entry{Asset: asset, Version: version, Content: history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}}
	files := map[string]store.File{"deep/nested/fact": {Entry: e, Bytes: data}}
	expected, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 1, map[string]history.Entry{"deep/nested/fact": e})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := stageInitialBase(ctx, d, raw, pin, 1, binding.Digest{}, files); err == nil {
		t.Fatal("wrong manifest digest accepted")
	}
	ref, err := stageInitialBase(ctx, d, raw, pin, 1, expected, files)
	if err != nil {
		t.Fatal(err)
	}
	s.Base = ref
	got, err := readBase(ctx, d, s)
	if err != nil || !bytes.Equal(got["deep/nested/fact"].Bytes, data) {
		t.Fatal(got, err)
	}
	if again, err := d.ReadRecord(); err != nil || !bytes.Equal(again, raw) {
		t.Fatal("state advanced before transition", err)
	}
	if _, err := live.List(".", 0); err != nil {
		t.Fatal("live root modified", err)
	}
	if _, err := stageInitialBase(ctx, d, raw, pin, 1, expected, files); err == nil {
		t.Fatal("unreferenced generation overwritten")
	}
	path := filepath.Join(slot.path, "generations", ref.Generation.ID, "files", "deep", "nested", "fact")
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0400 {
		t.Fatal("protected file not read-only", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBase(ctx, d, s); err == nil {
		t.Fatal("corrupt staged bytes accepted")
	}
}

func TestPrepareExplicitGenesis(t *testing.T) {
	s, _ := readyFixture("/fixture/live", RootIdentity{1, 2, 3})
	pin, _ := history.ParseUUID(testUUID(20))
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 0, map[string]history.Entry{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareBase(s, pin, 0, digest, nil); err == nil {
		t.Fatal("missing snapshot treated as empty")
	}
	ref, raw, err := prepareBase(s, pin, 0, digest, map[string]store.File{})
	if err != nil {
		t.Fatal(err)
	}
	s.Base = ref
	got, err := verifyManifest(raw, s)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
