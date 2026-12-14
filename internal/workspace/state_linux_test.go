//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

func testUUID(n byte) string {
	var id history.UUID
	id[6], id[8], id[15] = 0x40, 0x80, n
	return uuidText(id)
}

func readyFixture(path string, id RootIdentity) (stateRecord, []byte) {
	m := baseManifest{
		Version: 1, Complete: true, Repository: testUUID(1), Strand: testUUID(2),
		Revision: testUUID(6), Sequence: "1",
		Items: []manifestItem{{"facts.md", testUUID(8), testUUID(9), "3", digestText([]byte("old"))}},
	}
	raw, _ := json.Marshal(m)
	repo, _ := history.ParseUUID(m.Repository)
	strand, _ := history.ParseUUID(m.Strand)
	rev, _ := history.ParseUUID(m.Revision)
	a, _ := history.ParseUUID(testUUID(8))
	v, _ := history.ParseUUID(testUUID(9))
	h, _ := hex.DecodeString(m.Items[0].Digest)
	e := history.Entry{Asset: a, Version: v, Content: history.Content{Length: 3}}
	copy(e.Content.Digest[:], h)
	d, _ := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, 1, map[string]history.Entry{"facts.md": e})
	return stateRecord{
		Version: 1, Workspace: testUUID(10), RootPath: path, Root: rootRecord(id),
		Repository: m.Repository, Strand: m.Strand, Principal: testUUID(3),
		Authority: "v1:" + testUUID(11) + ":" + testUUID(12) + ":" + strings.Repeat("a", 64),
		Profile:   "fixture", Phase: "READY", Carry: []string{},
		Base: &baseRef{Generation: artifactRef{testUUID(13), digestText(raw)}, Revision: m.Revision,
			Sequence: m.Sequence, Count: "1", ManifestDigest: hex.EncodeToString(d[:])},
	}, raw
}

func TestCanonicalState(t *testing.T) {
	s, manifest := readyFixture("/fixture/live", RootIdentity{1, 2, 3})
	raw, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodeState(raw); err != nil {
		t.Fatal(err)
	}
	if _, err = verifyManifest(manifest, s); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"version":1`, `"Version":1`, 1),
		strings.Replace(string(raw), `"package":null,`, "", 1),
		strings.Replace(string(raw), `"carry":[]`, `"carry":null`, 1),
		strings.Replace(string(raw), `"phase":"READY"`, `"phase":"PENDING"`, 1),
		strings.Replace(string(raw), `"profile_hint":"fixture"`, `"profile_hint":"\ud800"`, 1),
		string(raw) + " ",
	} {
		if _, err = decodeState([]byte(bad)); err == nil {
			t.Fatal("noncanonical/invalid state accepted", bad)
		}
	}
	s.Carry = []string{"x", "x"}
	if _, err = encodeState(s); err == nil {
		t.Fatal("duplicate carry accepted")
	}
}

func TestReadyScanVerifiedBase(t *testing.T) {
	livePath, live := fixtureRoot(t)
	statePath, protected := fixtureRoot(t)
	s, manifest := readyFixture(livePath, live.id)
	gen := filepath.Join(statePath, "generations", s.Base.Generation.ID)
	if err := os.MkdirAll(filepath.Join(gen, "files"), 0700); err != nil {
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
	} {
		if err := os.WriteFile(file.path, file.data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := LockRecords(statePath, protected.id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	got, err := readyScan(ctx, d, live, s.Workspace)
	if err != nil || len(got.Changes) != 1 || got.Changes[0] != (ScanChange{"facts.md", 2}) {
		t.Fatal(got, err)
	}
	if _, err = readyScan(ctx, d, live, testUUID(99)); err == nil {
		t.Fatal("wrong registration accepted")
	}
	p := filepath.Join(gen, "files", "extra")
	if err = os.WriteFile(p, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readyScan(ctx, d, live, s.Workspace); err == nil {
		t.Fatal("extra protected file accepted")
	}
	if err = os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(gen, "files", "facts.md"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readyScan(ctx, d, live, s.Workspace); err == nil {
		t.Fatal("corrupt baseline accepted")
	}
	after, err := os.ReadFile(filepath.Join(livePath, "facts.md"))
	if err != nil || !bytes.Equal(after, []byte("new")) {
		t.Fatal("live bytes changed", err)
	}
}
