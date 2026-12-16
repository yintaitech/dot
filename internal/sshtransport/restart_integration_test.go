package sshtransport

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Test-only pre-restart input material. The post-restart probe deliberately
// resends the original, already barred key at the low-level wire entry;
// ordinary clients continue to prohibit automatic retries.
type restartProposal struct {
	Query                         wire.RecoveryRequest
	Input                         binding.Digest
	Descriptor, Metadata, Content []byte
}

func TestOpenSSHRestartBarrierReplay(t *testing.T) {
	if os.Getenv("DOT_E5_PG_RESTART_FIXTURE") != "1" || os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable PG restart fixture only")
	}
	phase := os.Getenv("DOT_E5_PG_RESTART_PHASE")
	if phase != "seed" && phase != "verify" {
		t.Fatal("missing restart fixture phase")
	}
	stage := privateTransferFixture(t)
	host, err := os.ReadFile("/fixture/host.pub")
	if err != nil || len(strings.Fields(string(host))) < 2 {
		t.Fatal("fixture host", err)
	}
	p := Profile{Host: "127.0.0.1", Port: 2222, User: "dotfixture", IdentityFile: "/fixture/client",
		HostKey: strings.Fields(string(host))[1], AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	original, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := wire.RecoveryRequest{Operation: "commit", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		Original: original, Owner: p.PrincipalID, Repository: "00000000-0000-4000-8000-000000000001",
		Strand: os.Getenv("DOT_E5_RESTART_STRAND"), Request: os.Getenv("DOT_E5_RESTART_BARRIER")}
	id := func(s string) history.UUID {
		t.Helper()
		u, e := history.ParseUUID(s)
		if e != nil {
			t.Fatal(e)
		}
		return u
	}
	repo, strand, owner, request := id(q.Repository), id(q.Strand), id(q.Owner), id(q.Request)
	scope := history.Scope{Repository: repo, Strand: strand}
	fetch := func() wire.SnapshotManifest {
		t.Helper()
		s, e := RunSnapshot(ctx, p, original, wire.SnapshotRequest{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
			RepositoryID: q.Repository, StrandID: q.Strand}, stage)
		if e != nil || s.Manifest.Sequence != 0 || len(s.Manifest.Entries) != 0 {
			t.Fatal("expected exact empty Genesis", s.Manifest, e)
		}
		return s.Manifest
	}
	base := fetch()
	data := []byte("late proposed bytes\n")
	hash := binding.Hash(data)
	makeProposal := func(message string) restartProposal {
		d, e := history.BaseDigest(scope, base.Revision, base.Sequence, base.Entries)
		if e != nil {
			t.Fatal(e)
		}
		asset := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), repo[:], strand[:], owner[:], request[:],
			base.Revision[:], binding.U64(base.Sequence), d[:], []byte{0, 0}, binding.U64(1),
			binding.LengthBytes([]byte("late.md")), []byte{1}, hash[:], binding.U64(uint64(len(data))))
		meta := binding.Metadata([]byte(message), nil)
		return restartProposal{Query: q, Input: binding.InputDigest(binding.Hash(asset), meta),
			Descriptor: binding.Descriptor(asset, meta), Metadata: meta, Content: data}
	}
	path := "/fixture/pg-restart/barrier-proposal.json"
	if phase == "seed" {
		exact := makeProposal("original proposal")
		raw, e := json.Marshal(exact)
		if e != nil {
			t.Fatal(e)
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(raw); e != nil {
			f.Close()
			t.Fatal(e)
		}
		if e = f.Sync(); e != nil {
			f.Close()
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
		t.Log("original exact upload prepared before resolve/restart")
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var exact restartProposal
	if err = json.Unmarshal(raw, &exact); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := json.Marshal(makeProposal("original proposal"))
	if err != nil || string(rebuilt) != string(raw) {
		t.Fatal("retained original input differs from independent post-restart calculation", err)
	}
	changed := makeProposal("changed proposal")
	if exact.Input == changed.Input {
		t.Fatal("invalid changed binding")
	}
	for _, v := range []restartProposal{exact, changed} {
		u := CommitUpload{Query: v.Query, Input: v.Input, Descriptor: v.Descriptor, Metadata: v.Metadata,
			Contents: map[binding.Digest][]byte{binding.Hash(v.Content): v.Content}}
		result, e := RunCommit(ctx, p, original, stage, func(i wire.Identity, b string) (CommitUpload, error) {
			if b != original || i.PrincipalID != p.PrincipalID {
				return CommitUpload{}, ErrAuthority
			}
			return u, nil
		})
		if e != nil || result.Status != "NOT_ACCEPTED" || result.Reason != "RESOLVED" || result.Input != nil {
			t.Fatal("barrier changed or lost", result, e)
		}
	}
	final := fetch()
	if final.Revision != base.Revision || final.Digest != base.Digest {
		t.Fatal("old barrier permitted a new revision")
	}
}
