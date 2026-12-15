package sshtransport

import (
	"context"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestOpenSSHSnapshotFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
	stage := privateTransferFixture(t)
	key, err := os.ReadFile("/fixture/host.pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(key))
	if len(fields) < 2 {
		t.Fatal("fixture host key")
	}
	p := Profile{
		Host:         "127.0.0.1",
		Port:         2222,
		User:         "dotfixture",
		IdentityFile: "/fixture/client",
		HostKey:      fields[1],
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "00000000-0000-4000-8000-000000000003",
	}
	b, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := wire.SnapshotRequest{
		AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		RepositoryID: "00000000-0000-4000-8000-000000000001",
		StrandID:     "00000000-0000-4000-8000-000000000002",
		RevisionID:   "00000000-0000-4000-8000-00000000003c",
	}
	got, err := RunSnapshot(ctx, p, b, q, stage)
	if err != nil || len(got.Manifest.Entries) == 0 {
		t.Fatal(got.Manifest, err)
	}
	pin, _ := history.ParseUUID(q.RevisionID)
	if got.Manifest.Revision != pin {
		t.Fatal("wrong pin")
	}
	for _, e := range got.Manifest.Entries {
		if history.CheckContent(e.Content, got.Contents[e.Content.Digest]) != nil {
			t.Fatal("wrong bytes")
		}
	}
	// Independently expected R6 -> R7: binary and keep unchanged,
	// new.md shares old facts.md bytes; only updated facts is missing.
	base := got
	q.BaseManifest = hex.EncodeToString(base.Manifest.Digest[:])
	q.RevisionID = "00000000-0000-4000-8000-000000000046"
	next, err := RunIncrementalSnapshot(ctx, p, b, q, stage, base.Contents)
	if err != nil || next.Manifest.Sequence != 7 || next.DownloadedStreams != 1 || next.DownloadedBytes != 8 || len(next.Manifest.Entries) != 4 {
		t.Fatal(next.Manifest, next.DownloadedStreams, next.DownloadedBytes, err)
	}
	for _, e := range next.Manifest.Entries {
		if history.CheckContent(e.Content, next.Contents[e.Content.Digest]) != nil {
			t.Fatal("wrong target bytes")
		}
	}
	t.Logf("R6 -> R7 transferred %d content stream, %d bytes", next.DownloadedStreams, next.DownloadedBytes)
	q.BaseManifest = hex.EncodeToString(next.Manifest.Digest[:])
	same, err := RunIncrementalSnapshot(ctx, p, b, q, stage, next.Contents)
	if err != nil || same.DownloadedStreams != 0 || same.DownloadedBytes != 0 || same.Manifest.Digest != next.Manifest.Digest {
		t.Fatal(same, err)
	}
	reuse := map[binding.Digest][]byte{}
	for d, data := range next.Contents {
		reuse[d] = data
	}
	reuse[next.Manifest.Entries["binary.dat"].Content.Digest] = []byte{0, 0, 0}
	repaired, err := RunIncrementalSnapshot(ctx, p, b, q, stage, reuse)
	if err != nil || repaired.DownloadedStreams != 1 || repaired.DownloadedBytes != 3 ||
		history.CheckContent(next.Manifest.Entries["binary.dat"].Content, repaired.Contents[next.Manifest.Entries["binary.dat"].Content.Digest]) != nil {
		t.Fatal("corrupt hint not refetched", repaired, err)
	}
	t.Log("same pin transferred 0 bytes; corrupt hint refetched 3 bytes")
	q.BaseManifest = ""
	q.RevisionID = "00000000-0000-4000-8000-000000000005"
	got, err = RunSnapshot(ctx, p, b, q, stage)
	if err != nil || got.Manifest.Sequence != 0 || got.Manifest.Entries == nil || len(got.Manifest.Entries) != 0 {
		t.Fatal(got.Manifest, err)
	}
	q.RevisionID = "00000000-0000-4000-8000-000000000063"
	if got, err := RunSnapshot(ctx, p, b, q, stage); err != wire.ErrRemoteDenied || got.Contents != nil {
		t.Fatal("missing revision", err)
	}
}
