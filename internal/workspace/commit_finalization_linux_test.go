//go:build linux

package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

func TestCommitFinalizationPreservesPostFreezeEdit(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(live.path, "nested/fact")
	if err := os.WriteFile(path, []byte("frozen"), 0600); err != nil {
		t.Fatal(err)
	}
	view, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	metadata := binding.Metadata([]byte("review"), nil)
	expect := binding.InputDigest(binding.Hash(view.Descriptor), metadata)
	p, err := prepareGuardedPending(ctx, d, live, sessionAssociation{Authority: s.Authority, Principal: s.Principal}, metadata, expect)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err = loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	revision, transaction, seq := testUUID(70), testUUID(71), "2"
	e := wire.RecoveryEnd{RecoveryRequest: recoveryQuery(*p, "commit"), Serving: s.Authority,
		Status: "ACCEPTED", Reason: "ACCEPTED", Input: &p.Record.Input, Base: &s.Base.Revision,
		BaseSeq: &s.Base.Sequence, Revision: &revision, Sequence: &seq, Transaction: &transaction}
	bad := e
	bad.Request = testUUID(72)
	if _, err := recordCommitTerminal(d, s, *p, bad); err == nil {
		t.Fatal("other key accepted")
	}
	s, err = recordCommitTerminal(d, s, *p, e)
	if err != nil || s.Phase != "TERMINAL_FINALIZING" {
		t.Fatal(s, err)
	}
	d.Close()
	d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err = loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	p, err = loadPending(ctx, d, s, true)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := pendingCandidate(ctx, d, *p)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]history.Entry{}
	contents := map[binding.Digest][]byte{}
	for path, f := range candidate {
		entry := f.Entry
		entry.Version, _ = history.ParseUUID(testUUID(73))
		entries[path] = entry
		contents[entry.Content.Digest] = f.Bytes
	}
	pin, _ := history.ParseUUID(revision)
	digest, err := history.BaseDigest(p.Input.Scope, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: pin, Sequence: 2, Entries: entries, Digest: digest}, Contents: contents}
	wrong := snapshot
	wrong.Manifest.Sequence = 3
	if _, err := finalizeCommit(ctx, d, s, *p, &wrong); err == nil {
		t.Fatal("wrong pin accepted")
	}
	s, err = finalizeCommit(ctx, d, s, *p, &snapshot)
	if err != nil || s.Phase != "READY" || s.Base.Revision != revision || s.Pending != nil ||
		s.Finalization != nil || s.LatestCommit == nil || !s.CommitCleanup {
		t.Fatal(s, err)
	}
	if err := finishCommitCleanup(ctx, d, s); err != nil {
		t.Fatal(err)
	}
	s, err = loadSelectedState(d)
	if err != nil || s.CommitCleanup {
		t.Fatal(s, err)
	}
	base, err := readBase(ctx, d, s)
	if err != nil || !bytes.Equal(base["nested/fact"].Bytes, []byte("frozen")) {
		t.Fatal(base, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, []byte("later")) {
		t.Fatal("live edit overwritten", got, err)
	}
}
