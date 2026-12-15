//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

func checkoutHostFixture(t *testing.T) (CheckoutHost, CheckoutSelection, *Root, wire.SnapshotData) {
	t.Helper()
	_, regRoot := fixtureRoot(t)
	if e := InitializeRegistryV2(context.Background(), regRoot.path, regRoot.id); e != nil {
		t.Fatal(e)
	}
	_, live := fixtureRoot(t)
	stage, _ := fixtureRoot(t)
	key := binding.Join([]byte{0, 0, 0, 11}, []byte("ssh-ed25519"), []byte{0, 0, 0, 32}, bytes.Repeat([]byte{42}, 32))
	h := CheckoutHost{
		RegistryPath: regRoot.path, RegistryID: regRoot.id, StageDir: stage, ProfileName: "fixture",
		Profile: sshtransport.Profile{Host: "127.0.0.1", Port: 2222, User: "fixture", IdentityFile: "/fixture/client",
			HostKey: base64.StdEncoding.EncodeToString(key), AuthorityID: testUUID(11), ActivationID: testUUID(12), PrincipalID: testUUID(3)},
	}
	q := CheckoutSelection{Root: live.path, Repository: testUUID(1), Strand: testUUID(2), Revision: testUUID(20)}
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	pin, _ := history.ParseUUID(q.Revision)
	asset, _ := history.ParseUUID(testUUID(21))
	version, _ := history.ParseUUID(testUUID(22))
	data := []byte("verified bytes")
	hash := binding.Hash(data)
	entries := map[string]history.Entry{"nested/fact": {Asset: asset, Version: version, Content: history.Content{Digest: hash, Length: uint64(len(data))}}}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 1, entries)
	if err != nil {
		t.Fatal(err)
	}
	return h, q, live, wire.SnapshotData{
		Manifest: wire.SnapshotManifest{Revision: pin, Sequence: 1, Entries: entries, Digest: digest},
		Contents: map[binding.Digest][]byte{hash: data},
	}
}

func TestCheckoutCoordinatorRecovery(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	calls := 0
	fetch := func(_ context.Context, p sshtransport.Profile, original string, r wire.SnapshotRequest, stage string) (wire.SnapshotData, error) {
		calls++
		if r.RepositoryID != q.Repository || r.StrandID != q.Strand || r.RevisionID != q.Revision ||
			r.AuthorityID != p.AuthorityID || stage != h.StageDir {
			t.Fatal("unexpected remote selector")
		}
		if got, err := p.Binding(); err != nil || got != original {
			t.Fatal("wrong original binding", err)
		}
		return data, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, 1); !errors.Is(err, ErrUnsafe) || calls != 1 {
		t.Fatal("interruption", err, calls)
	}
	wrong := q
	wrong.Revision = testUUID(99)
	if _, err := checkoutInitial(ctx, h, wrong, fetch, -1); err == nil || calls != 1 {
		t.Fatal("recovery repinned", err, calls)
	}
	got, err := checkoutInitial(ctx, h, q, fetch, -1)
	if err != nil || got.Revision != q.Revision || got.Sequence != 1 || got.Count != 1 || calls != 1 {
		t.Fatal(got, err, calls)
	}
	b, err := os.ReadFile(filepath.Join(live.path, "nested/fact"))
	if err != nil || string(b) != "verified bytes" {
		t.Fatal(b, err)
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err == nil || calls != 1 {
		t.Fatal("initial checkout silently updated existing READY", err)
	}
}

func TestCheckoutCoordinatorIncompleteRemote(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return wire.SnapshotData{}, errors.New("incomplete remote response")
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err == nil {
		t.Fatal("incomplete result accepted")
	}
	if _, err := live.List(".", 0); err != nil {
		t.Fatal("remote failure changed live root", err)
	}
	fetch = func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal("valid retry before any intent failed", err)
	}
}
