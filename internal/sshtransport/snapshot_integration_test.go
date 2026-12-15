package sshtransport

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestOpenSSHSnapshotFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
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
	got, err := RunSnapshot(ctx, p, b, q, "/fixture")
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
	q.RevisionID = "00000000-0000-4000-8000-000000000005"
	got, err = RunSnapshot(ctx, p, b, q, "/fixture")
	if err != nil || got.Manifest.Sequence != 0 || got.Manifest.Entries == nil || len(got.Manifest.Entries) != 0 {
		t.Fatal(got.Manifest, err)
	}
	q.RevisionID = "00000000-0000-4000-8000-000000000063"
	if got, err := RunSnapshot(ctx, p, b, q, "/fixture"); err == nil || got.Contents != nil {
		t.Fatal("missing revision published")
	}
}
