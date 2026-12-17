//go:build linux

package sshtransport

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestOpenSSHE63LargeLegalDescriptor(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" || os.Getenv("DOT_E6_RESOURCE_BOUNDARIES") != "1" {
		t.Skip("explicit disposable E6 resources SSH profile")
	}
	host, err := os.ReadFile("/fixture/host.pub")
	if err != nil || len(strings.Fields(string(host))) < 2 {
		t.Fatal("fixture host key", err)
	}
	raw, err := os.ReadFile("/fixture/e63-descriptor-add.json")
	if err != nil {
		t.Fatal(err)
	}
	var add map[string]json.RawMessage
	var scopeData map[string]string
	if err := json.Unmarshal(raw, &add); err != nil || string(add["status"]) != "\"OK\"" {
		t.Fatal("invalid Add fixture", err)
	}
	if err := json.Unmarshal(add["scope"], &scopeData); err != nil {
		t.Fatal(err)
	}
	repoID, strandID := scopeData["repository_id"], scopeData["strand_id"]
	p := Profile{Host: "127.0.0.1", Port: 2222, User: "dotfixture", IdentityFile: "/fixture/client",
		HostKey: strings.Fields(string(host))[1], AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	original, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	parse := func(s string) history.UUID {
		t.Helper()
		id, e := history.ParseUUID(s)
		if e != nil {
			t.Fatal(s, e)
		}
		return id
	}
	scope := history.Scope{Repository: parse(repoID), Strand: parse(strandID)}
	stage := privateTransferFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	snap := func(pin string) wire.SnapshotData {
		t.Helper()
		s, e := RunSnapshot(ctx, p, original, wire.SnapshotRequest{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
			RepositoryID: repoID, StrandID: strandID, RevisionID: pin}, stage)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	genesis := snap("").Manifest
	if genesis.Sequence != 0 || len(genesis.Entries) != 0 {
		t.Fatal("expected empty Genesis", genesis)
	}
	owner := parse(p.PrincipalID)
	const request = "00000000-0000-4000-8000-000000000e63"
	key := parse(request)
	const items = 1000
	if history.MaxChanges != items {
		t.Fatal("L15 fixture does not match supported changes bound")
	}
	as := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), scope.Repository[:], scope.Strand[:], owner[:], key[:],
		genesis.Revision[:], binding.U64(0), genesis.Digest[:], []byte{0, 0}, binding.U64(items))
	emptyHash := binding.Hash(nil)
	pathFor := func(i int) string {
		return fmt.Sprintf("%04d%s", i, strings.Repeat("a", 251)) + "/" + strings.Repeat("b", 255) +
			"/" + strings.Repeat("c", 255) + "/" + strings.Repeat("d", 255)
	}
	for i := 0; i < items; i++ {
		path := pathFor(i)
		if len(path) != 1023 || history.ValidatePath(path) != nil {
			t.Fatal("invalid long path fixture")
		}
		as = append(as, binding.Join(binding.LengthBytes([]byte(path)), []byte{1}, emptyHash[:], binding.U64(0))...)
	}
	m := binding.Metadata([]byte("legal >1MiB accepting descriptor"), nil)
	descriptor := binding.Descriptor(as, m)
	if len(descriptor) <= wire.MaxLogicalControl || len(descriptor) > wire.MaxCommitDescriptor {
		t.Fatal("fixture does not distinguish logical control and descriptor", len(descriptor))
	}
	q := wire.RecoveryRequest{Operation: "commit", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		Original: original, Owner: p.PrincipalID, Repository: repoID, Strand: strandID, Request: request}
	u := CommitUpload{Query: q, Input: binding.InputDigest(binding.Hash(as), m), Descriptor: descriptor,
		Metadata: m, Contents: map[binding.Digest][]byte{emptyHash: {}}}
	accepted, err := RunCommit(ctx, p, original, stage, func(identity wire.Identity, b string) (CommitUpload, error) {
		if identity.PrincipalID != p.PrincipalID || b != original {
			return CommitUpload{}, ErrAuthority
		}
		return u, nil
	})
	if err != nil || accepted.Status != "ACCEPTED" || accepted.Revision == nil || accepted.Sequence == nil || *accepted.Sequence != "1" {
		t.Fatal(accepted, err)
	}
	fixed := snap(*accepted.Revision)
	if fixed.Manifest.Sequence != 1 || len(fixed.Manifest.Entries) != items {
		t.Fatal("wrong committed snapshot", fixed.Manifest.Sequence, len(fixed.Manifest.Entries))
	}
	for i := 0; i < items; i++ {
		entry, ok := fixed.Manifest.Entries[pathFor(i)]
		if !ok || entry.Content.Length != 0 || entry.Content.Digest != emptyHash {
			t.Fatal("missing or inexact long path", i)
		}
	}
	t.Logf("E6_L15_REAL_DESCRIPTOR complete bytes=%d paths=%d explicit_pin=true every_asset_verified=true", len(descriptor), items)
}
