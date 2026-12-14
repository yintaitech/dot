package wire

import (
	"bytes"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestSnapshotComplete(t *testing.T) {
	q := SnapshotRequest{
		AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222",
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002",
		RevisionID: "00000000-0000-4000-8000-000000000005",
	}
	pin, _ := history.ParseUUID(q.RevisionID)
	asset, _ := history.ParseUUID("00000000-0000-4000-8000-000000000006")
	version, _ := history.ParseUUID("00000000-0000-4000-8000-000000000007")
	data := []byte{0, 255, 10}
	h := binding.Hash(data)
	entries := map[string]history.Entry{"汉字": {Asset: asset, Version: version, Content: history.Content{Digest: h, Length: 3}}}
	d, err := history.BaseDigest(snapshotScope(q), pin, 1, entries)
	if err != nil {
		t.Fatal(err)
	}
	m := SnapshotManifest{Revision: pin, Sequence: 1, Entries: entries, Digest: d}
	var raw bytes.Buffer
	if err := SendSnapshot(func(f Frame) error { return WriteFrame(&raw, f) }, q, m, map[binding.Digest][]byte{h: data}); err != nil {
		t.Fatal(err)
	}
	complete := bytes.Clone(raw.Bytes())
	got, err := ReceiveSnapshot(bytes.NewReader(complete), q)
	if err != nil || got.Manifest.Digest != d || !bytes.Equal(got.Contents[h], data) {
		t.Fatal(got, err)
	}
	for _, bad := range [][]byte{complete[:len(complete)-1], append(bytes.Clone(complete), 0)} {
		got, err := ReceiveSnapshot(bytes.NewReader(bad), q)
		if err == nil || got.Contents != nil {
			t.Fatal("partial output published")
		}
	}
	badQ := q
	badQ.StrandID = q.RepositoryID
	if got, err := ReceiveSnapshot(bytes.NewReader(complete), badQ); err == nil || got.Contents != nil {
		t.Fatal("wrong scope published")
	}
}

func TestSnapshotExplicitEmpty(t *testing.T) {
	q := SnapshotRequest{
		AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222",
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002",
		RevisionID: "00000000-0000-4000-8000-000000000005",
	}
	pin, _ := history.ParseUUID(q.RevisionID)
	entries := map[string]history.Entry{}
	d, err := history.BaseDigest(snapshotScope(q), pin, 0, entries)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if err := SendSnapshot(func(f Frame) error { return WriteFrame(&raw, f) }, q,
		SnapshotManifest{Revision: pin, Entries: entries, Digest: d}, map[binding.Digest][]byte{}); err != nil {
		t.Fatal(err)
	}
	got, err := ReceiveSnapshot(&raw, q)
	if err != nil || got.Manifest.Entries == nil || len(got.Manifest.Entries) != 0 {
		t.Fatal(got, err)
	}
}
