package wire

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

type capturedSnapshotNeed struct {
	bytes.Buffer
	closed bool
}

func (c *capturedSnapshotNeed) Close() error {
	c.closed = true
	return nil
}

func TestIncrementalSnapshotExactNeedAndCompletion(t *testing.T) {
	q := SnapshotRequest{
		AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222",
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002",
		RevisionID: "00000000-0000-4000-8000-000000000005", BaseManifest: strings.Repeat("a", 64),
	}
	id := func(s string) history.UUID {
		u, err := history.ParseUUID("00000000-0000-4000-8000-0000000000" + s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	a, b := []byte("same"), []byte("changed")
	da, db := binding.Hash(a), binding.Hash(b)
	entries := map[string]history.Entry{
		"a": {Asset: id("06"), Version: id("07"), Content: history.Content{Digest: da, Length: uint64(len(a))}},
		"b": {Asset: id("08"), Version: id("09"), Content: history.Content{Digest: db, Length: uint64(len(b))}},
		"c": {Asset: id("0a"), Version: id("0b"), Content: history.Content{Digest: da, Length: uint64(len(a))}},
	}
	m := SnapshotManifest{Revision: id("05"), Sequence: 1, Entries: entries}
	var err error
	m.Digest, err = history.BaseDigest(snapshotScope(q), m.Revision, m.Sequence, entries)
	if err != nil {
		t.Fatal(err)
	}
	content := map[binding.Digest][]byte{da: a, db: b}
	wanted := map[binding.Digest]uint64{da: uint64(len(a)), db: uint64(len(b))}
	reuse := map[binding.Digest][]byte{da: a, db: []byte("wrong!!")}
	var need, output bytes.Buffer
	sendNeed := func(f Frame) error { return WriteFrame(&need, f) }
	if err := SendCommitBytes(sendNeed, "snapshot_needed", db[:]); err != nil {
		t.Fatal(err)
	}
	send := func(f Frame) error { return WriteFrame(&output, f) }
	if err := SendIncrementalSnapshot(send, &need, q, m, content); err != nil {
		t.Fatal(err)
	}
	complete := bytes.Clone(output.Bytes())
	ask := &capturedSnapshotNeed{}
	got, err := ReceiveIncrementalSnapshot(bytes.NewReader(complete), ask, q, reuse)
	if err != nil || !ask.closed || got.DownloadedStreams != 1 || got.DownloadedBytes != uint64(len(b)) ||
		!bytes.Equal(got.Contents[da], a) || !bytes.Equal(got.Contents[db], b) {
		t.Fatal(got, err)
	}
	requested, err := readSnapshotNeed(&ask.Buffer, wanted)
	if err != nil || len(requested) != 1 || !requested[db] {
		t.Fatal(requested, err)
	}
	for _, bad := range [][]byte{complete[:len(complete)-1], append(bytes.Clone(complete), 0)} {
		if got, err := ReceiveIncrementalSnapshot(bytes.NewReader(bad), &capturedSnapshotNeed{}, q, reuse); err == nil || got.Contents != nil {
			t.Fatal("incomplete result published")
		}
	}
	unknown := binding.Hash([]byte("outside target"))
	for _, raw := range [][]byte{unknown[:], append(bytes.Clone(db[:]), db[:]...), {1, 2}} {
		need.Reset()
		output.Reset()
		if err := SendCommitBytes(sendNeed, "snapshot_needed", raw); err != nil {
			t.Fatal(err)
		}
		if err := SendIncrementalSnapshot(send, &need, q, m, content); err == nil {
			t.Fatal("invalid missing set accepted")
		}
	}
}
