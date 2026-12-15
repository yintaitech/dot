//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func TestFreezeAssetDescriptorRoundTrip(t *testing.T) {
	s, _ := readyFixture("/fixture/live", RootIdentity{1, 2, 3})
	a, _ := history.ParseUUID(testUUID(8))
	v, _ := history.ParseUUID(testUUID(9))
	old := []byte("old")
	base := map[string]store.File{"facts.md": {Entry: history.Entry{Asset: a, Version: v, Content: history.Content{Length: 3, Digest: binding.Hash(old)}}, Bytes: old}}
	scan := &ScanResult{Files: map[string][]byte{"facts.md": []byte("new"), "汉字": {0, 255}}}
	candidate := candidateFromScan(base, scan)
	req, _ := history.ParseUUID(testUUID(33))
	descriptor, changes, err := deriveAsset(s, req, base, candidate)
	if err != nil || len(changes) != 2 {
		t.Fatal(changes, err)
	}
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	owner, _ := history.ParseUUID(s.Principal)
	metadata := binding.Metadata([]byte("reviewed"), nil)
	in, err := store.DecodeInput(binding.Descriptor(descriptor, metadata), metadata, binding.InputDigest(binding.Hash(descriptor), metadata), history.Scope{Repository: repo, Strand: strand}, store.Actor{Principal: owner})
	if err != nil || in.Request != req || len(in.Changes) != 2 {
		t.Fatal(in, err)
	}
	result, err := in.Candidate(map[string]history.Entry{"facts.md": base["facts.md"].Entry})
	if err != nil || result["汉字"] != candidate["汉字"].Entry.Content || result["facts.md"] != candidate["facts.md"].Entry.Content {
		t.Fatal(result, err)
	}
}

func TestLocalFreezeImmutableView(t *testing.T) {
	livePath, live := fixtureRoot(t)
	statePath, protected := fixtureRoot(t)
	s, manifest := readyFixture(livePath, live.id)
	gen := filepath.Join(statePath, "generations", s.Base.Generation.ID)
	if err := os.MkdirAll(filepath.Join(gen, "files"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(statePath, "packages"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	record, err := encodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(statePath, "lock"), nil},
		{filepath.Join(statePath, "state"), record},
		{filepath.Join(gen, "manifest"), manifest},
		{filepath.Join(gen, "files", "facts.md"), []byte("old")},
		{filepath.Join(livePath, "facts.md"), []byte("new")},
		{filepath.Join(livePath, "extra"), []byte("included")},
	} {
		if err := os.WriteFile(file.path, file.data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := LockRecords(statePath, protected.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	first, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if first.Package.Asset != digestText(first.Descriptor) {
		t.Fatal("asset binding")
	}
	if err := os.WriteFile(filepath.Join(livePath, "facts.md"), []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(first.CandidatePath, "facts.md"))
	if err != nil || !bytes.Equal(got, []byte("new")) {
		t.Fatal(got, err)
	}
	second, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if second.Package.Request == first.Package.Request || second.Package.Asset == first.Package.Asset {
		t.Fatal("freeze reused request or binding")
	}
	current, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodeState(current)
	if err != nil || state.Package.ID != second.Package.Request || state.Pending != nil {
		t.Fatal(state, err)
	}
	if _, err := os.Stat(first.CandidatePath); !os.IsNotExist(err) {
		t.Fatal("retired view not reclaimed", err)
	}
	third, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil || third.Package.Request == second.Package.Request {
		t.Fatal(third, err)
	}
	current, err = d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	state, err = decodeState(current)
	if err != nil || state.RetiredPackage != nil || state.Package.ID != third.Package.Request {
		t.Fatal(state, err)
	}
	if _, err := hex.DecodeString(third.Package.Asset); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(third.CandidatePath, "facts.md")
	if err := os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("alter"), 0600); err != nil {
		t.Fatal(err)
	}
	base, err := readBase(ctx, d, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readFrozen(ctx, d, state, base, false); err == nil {
		t.Fatal("tampered immutable view accepted")
	}
}
