package sshtransport

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Real SSH, TLS and PostgreSQL, with an independently provisioned empty
// Strand. This tests transport and database acceptance, not local READY
// publication. No production endpoint or test-only authority bypass.
func TestOpenSSHCommitFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
	stage := privateTransferFixture(t)
	host, err := os.ReadFile("/fixture/host.pub")
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{
		Host:         "127.0.0.1",
		Port:         2222,
		User:         "dotfixture",
		IdentityFile: "/fixture/client",
		HostKey:      strings.Fields(string(host))[1],
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "00000000-0000-4000-8000-000000000003",
	}
	original, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := wire.RecoveryRequest{
		Operation: "commit", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		Original: original, Owner: p.PrincipalID,
		Repository: "00000000-0000-4000-8000-000000000001",
		Strand:     "00000000-0000-4000-8000-0000000000a3",
		Request:    "00000000-0000-4000-8000-0000000000c1",
	}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	scope := history.Scope{Repository: repo, Strand: strand}
	data := []byte{0, 255, 2, 10}
	hash := binding.Hash(data)
	mk := func(q wire.RecoveryRequest, base wire.SnapshotManifest, path, message string, include bool) CommitUpload {
		t.Helper()
		req, err := history.ParseUUID(q.Request)
		if err != nil {
			t.Fatal(err)
		}
		owner, err := history.ParseUUID(q.Owner)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := history.BaseDigest(scope, base.Revision, base.Sequence, base.Entries)
		if err != nil {
			t.Fatal(err)
		}
		asset := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), repo[:], strand[:], owner[:], req[:],
			base.Revision[:], binding.U64(base.Sequence), digest[:], []byte{0, 0}, binding.U64(1),
			binding.LengthBytes([]byte(path)), []byte{1}, hash[:], binding.U64(uint64(len(data))))
		metadata := binding.Metadata([]byte(message), nil)
		u := CommitUpload{Query: q, Input: binding.InputDigest(binding.Hash(asset), metadata),
			Descriptor: binding.Descriptor(asset, metadata), Metadata: metadata, Contents: map[binding.Digest][]byte{}}
		if include {
			u.Contents[hash] = data
		}
		return u
	}
	fetch := func(revision string) wire.SnapshotManifest {
		t.Helper()
		got, err := RunSnapshot(ctx, p, original, wire.SnapshotRequest{
			AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: q.Repository,
			StrandID: q.Strand, RevisionID: revision,
		}, stage)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got.Manifest.Entries {
			if history.CheckContent(e.Content, got.Contents[e.Content.Digest]) != nil {
				t.Fatal("incorrect content")
			}
		}
		return got.Manifest
	}
	prepare := func(u CommitUpload) func(wire.Identity, string) (CommitUpload, error) {
		return func(id wire.Identity, b string) (CommitUpload, error) {
			if id.PrincipalID != ownerString(p) || b != original {
				return CommitUpload{}, ErrAuthority
			}
			return u, nil
		}
	}
	base := fetch("")
	if base.Sequence != 0 || len(base.Entries) != 0 {
		t.Fatal("not independent Genesis", base)
	}
	first := mk(q, base, "first.dat", "wire initial", true)
	called := false
	abort := errors.New("fixture pre-send abort")
	if _, err := RunCommit(ctx, p, original, stage, func(id wire.Identity, b string) (CommitUpload, error) {
		called = true
		return CommitUpload{}, abort
	}); !called || !errors.Is(err, abort) {
		t.Fatal("callback before send", called, err)
	}
	if fetch("").Sequence != 0 {
		t.Fatal("aborted callback mutated history")
	}
	accepted, err := RunCommit(ctx, p, original, stage, prepare(first))
	if err != nil || accepted.Status != "ACCEPTED" || accepted.Sequence == nil || *accepted.Sequence != "1" || accepted.Revision == nil {
		t.Fatal(accepted, err)
	}
	one := fetch(*accepted.Revision)
	if one.Sequence != 1 || len(one.Entries) != 1 || one.Entries["first.dat"].Content.Digest != hash {
		t.Fatal(one)
	}
	// An explicit low-level protocol replay, not a client auto-retry.
	first.Contents = nil
	replay, err := RunCommit(ctx, p, original, stage, prepare(first))
	if err != nil || replay.Revision == nil || *replay.Revision != *accepted.Revision ||
		replay.Transaction == nil || accepted.Transaction == nil || *replay.Transaction != *accepted.Transaction {
		t.Fatal("replay changed acceptance", replay, err)
	}
	bad := mk(q, base, "first.dat", "different metadata", true)
	if got, err := RunCommit(ctx, p, original, stage, prepare(bad)); !errors.Is(err, wire.ErrCommitBindingMismatch) || got.Status != "" {
		t.Fatal("changed binding lost or accepted", got, err)
	}
	exact, err := RunCommit(ctx, p, original, stage, prepare(first))
	if err != nil || exact.Transaction == nil || *exact.Transaction != *accepted.Transaction {
		t.Fatal("binding conflict changed original", exact, err)
	}
	t.Log("SSH_COMMIT_BINDING_MISMATCH verified")
	q.Request = "00000000-0000-4000-8000-0000000000c2"
	second := mk(q, one, "second.dat", "reuse exact scoped content", false)
	two, err := RunCommit(ctx, p, original, stage, prepare(second))
	if err != nil || two.Status != "ACCEPTED" || two.Sequence == nil || *two.Sequence != "2" || two.Revision == nil {
		t.Fatal("existing content should require no upload", two, err)
	}
	final := fetch(*two.Revision)
	if len(final.Entries) != 2 || final.Entries["first.dat"] != one.Entries["first.dat"] ||
		final.Entries["second.dat"].Content.Digest != hash || final.Entries["second.dat"].Asset == one.Entries["first.dat"].Asset {
		t.Fatal(final)
	}
	// Explicitly resolved absent key cannot accept even valid input.
	q.Request = "00000000-0000-4000-8000-0000000000c3"
	resolve := q
	resolve.Operation = "resolve"
	barrier, err := RunRecovery(ctx, p, resolve, stage)
	if err != nil || barrier.Status != "NOT_ACCEPTED" || barrier.Input != nil {
		t.Fatal(barrier, err)
	}
	blocked, err := RunCommit(ctx, p, original, stage, prepare(mk(q, final, "third.dat", "blocked", false)))
	if err != nil || blocked.Reason != "RESOLVED" || blocked.Input != nil || fetch("").Sequence != 2 {
		t.Fatal(blocked, err)
	}
	// The fixture enrolls a second real SSH credential and grants it
	// Operator on this repository. A reused UUID names a separate request.
	otherProfile := p
	otherProfile.PrincipalID = "00000000-0000-4000-8000-0000000000e2"
	otherProfile.IdentityFile = "/client-fs/permission-writer-b"
	otherQuery := first.Query
	otherQuery.Owner = otherProfile.PrincipalID
	probe := otherQuery
	probe.Operation = "result"
	absent, err := RunRecovery(ctx, otherProfile, probe, stage)
	if err != nil || absent.Status != "UNKNOWN" {
		t.Fatal("other principal inherited existing receipt", absent, err)
	}
	otherInput := mk(otherQuery, final, "other-owner.dat", "other authenticated writer", true)
	otherEnd, err := RunCommit(ctx, otherProfile, original, stage, func(id wire.Identity, b string) (CommitUpload, error) {
		if id.PrincipalID != otherProfile.PrincipalID || b != original {
			return CommitUpload{}, ErrAuthority
		}
		return otherInput, nil
	})
	if err != nil || otherEnd.Status != "ACCEPTED" || otherEnd.Sequence == nil || *otherEnd.Sequence != "3" ||
		otherEnd.Revision == nil || *otherEnd.Revision == *accepted.Revision ||
		otherEnd.Transaction == nil || *otherEnd.Transaction == *accepted.Transaction {
		t.Fatal("same request UUID did not accept independently", otherEnd, err)
	}
	latest := fetch("")
	if latest.Sequence != 3 || len(latest.Entries) != 3 || latest.Entries["other-owner.dat"].Content.Digest != hash ||
		latest.Entries["first.dat"] != final.Entries["first.dat"] || latest.Entries["second.dat"] != final.Entries["second.dat"] {
		t.Fatal("accepted other-author state mismatch", latest)
	}
	old, err := RunCommit(ctx, p, original, stage, prepare(first))
	if err != nil || !reflect.DeepEqual(old, accepted) {
		t.Fatal("original exact receipt changed after other writer", old, accepted, err)
	}
	own, err := RunRecovery(ctx, otherProfile, probe, stage)
	if own.RecoveryRequest != probe {
		t.Fatal("second writer recovery request binding mismatch", own, probe)
	}
	// The operation describes this read, not the immutable receipt body.
	own.Operation = otherEnd.Operation
	if err != nil || !reflect.DeepEqual(own, otherEnd) {
		t.Fatal("second writer exact receipt mismatch", own, otherEnd, err)
	}
	t.Log("E6_T07_AUTHENTICATED_ACCEPT complete same_request_two_owners=true exact_receipts=true old_replay_after_head=true")

}

func ownerString(p Profile) string { return p.PrincipalID }
