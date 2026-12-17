//go:build linux

package sshtransport

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// The independent fixture caller submits one legitimate reviewed input on
// an authenticated real authority. The separate CLI process tests that a
// different input cannot overwrite that result. No local state is forged or
// cleared and the authority is never seeded with an artificial receipt.
func TestOpenSSHE6CLIBindingFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal("expected disposable container", err)
	}
	host, err := os.ReadFile("/fixture/host.pub")
	if err != nil || len(strings.Fields(string(host))) < 2 {
		t.Fatal("fixture host key", err)
	}
	p := Profile{
		Host: "127.0.0.1", Port: 2222, User: "dotfixture",
		IdentityFile: "/fixture/client", HostKey: strings.Fields(string(host))[1],
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "00000000-0000-4000-8000-000000000003",
	}
	original, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("/fixture/e6-a06-binding-freeze.json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Original string `json:"authority_binding"`
			Key      struct {
				Repository string `json:"repository_id"`
				Strand     string `json:"strand_id"`
				Owner      string `json:"owner_principal_id"`
				Request    string `json:"request_id"`
			} `json:"request_key"`
			Base       string `json:"base_revision_id"`
			Sequence   string `json:"base_sequence"`
			BaseDigest string `json:"base_manifest_digest"`
			Digest     string `json:"asset_digest"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	f := env.Data
	if f.Original != original || f.Key.Owner != p.PrincipalID || f.Sequence != "0" {
		t.Fatal("unexpected fixture scope")
	}
	uuid := func(s string) history.UUID {
		t.Helper()
		u, err := history.ParseUUID(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	repository, strand, owner, request, base := uuid(f.Key.Repository), uuid(f.Key.Strand), uuid(f.Key.Owner), uuid(f.Key.Request), uuid(f.Base)
	digest, err := hex.DecodeString(f.BaseDigest)
	if err != nil || len(digest) != 32 {
		t.Fatal("expected canonical genesis digest")
	}
	data := []byte("binding fixture bytes\n")
	hash := binding.Hash(data)
	assets := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), repository[:], strand[:], owner[:], request[:],
		base[:], binding.U64(0), digest, []byte{0, 0}, binding.U64(1),
		binding.LengthBytes([]byte("facts.md")), []byte{1}, hash[:], binding.U64(uint64(len(data))))
	h := binding.Hash(assets)
	if hex.EncodeToString(h[:]) != f.Digest {
		t.Fatal("independently encoded asset input does not match the exported freeze")
	}
	meta := binding.Metadata([]byte("first approved fixture input"), nil)
	q := wire.RecoveryRequest{
		Operation: "commit", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		Original: original, Owner: f.Key.Owner, Repository: f.Key.Repository,
		Strand: f.Key.Strand, Request: f.Key.Request,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	upload := CommitUpload{Query: q, Input: binding.InputDigest(h, meta),
		Descriptor: binding.Descriptor(assets, meta), Metadata: meta, Contents: map[binding.Digest][]byte{hash: data}}
	receipt, err := RunCommit(ctx, p, original, privateTransferFixture(t), func(id wire.Identity, got string) (CommitUpload, error) {
		if id.PrincipalID != q.Owner || got != original {
			return CommitUpload{}, ErrAuthority
		}
		return upload, nil
	})
	if err != nil || receipt.Status != "ACCEPTED" || receipt.Sequence == nil || *receipt.Sequence != "1" ||
		receipt.Input == nil || receipt.Transaction == nil || receipt.Revision == nil || receipt.Request != q.Request {
		t.Fatal("failed original authorized control", receipt, err)
	}
	b, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/fixture/e6-a06-binding-accepted.json", b, 0600); err != nil {
		t.Fatal(err)
	}
}
