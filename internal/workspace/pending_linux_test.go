//go:build linux

package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func TestGuardedPendingOriginalKey(t *testing.T) {
	livePath, live := fixtureRoot(t)
	statePath, protected := fixtureRoot(t)
	s, manifest := readyFixture(livePath, live.id)
	gen := filepath.Join(statePath, "generations", s.Base.Generation.ID)
	for _, path := range []string{filepath.Join(gen, "files"), filepath.Join(statePath, "packages"), filepath.Join(statePath, "pending")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	record, err := encodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(statePath, "lock"), nil},
		{filepath.Join(statePath, "state"), record},
		{filepath.Join(gen, "manifest"), manifest},
		{filepath.Join(gen, "files", "facts.md"), []byte("old")},
		{filepath.Join(livePath, "facts.md"), []byte("frozen")},
	} {
		if err := os.WriteFile(file.path, file.data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := LockRecords(statePath, protected.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	view, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	session := sessionAssociation{Authority: s.Authority, Principal: s.Principal}
	metadata := binding.Metadata([]byte("reviewed"), nil)
	expect := binding.InputDigest(binding.Hash(view.Descriptor), metadata)
	if _, err := prepareGuardedPending(ctx, d, live, session, metadata, binding.Hash(view.Descriptor)); !errors.Is(err, errReviewMismatch) {
		t.Fatal("asset-only expectation accepted", err)
	}
	if _, err := prepareGuardedPending(ctx, d, live, session, binding.Metadata([]byte("changed"), nil), expect); !errors.Is(err, errReviewMismatch) {
		t.Fatal("changed metadata accepted", err)
	}
	wrong := session
	wrong.Principal = testUUID(99)
	if _, err := prepareGuardedPending(ctx, d, live, wrong, metadata, expect); !errors.Is(err, store.ErrUnknown) {
		t.Fatal("wrong principal accepted", err)
	}
	if err := os.WriteFile(filepath.Join(livePath, "facts.md"), []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := prepareGuardedPending(ctx, d, live, session, metadata, expect)
	if err != nil {
		t.Fatal(err)
	}
	if p.Record.Request != view.Package.Request || p.Input.Digest != expect {
		t.Fatal("pending association changed")
	}
	d.Close()
	d, err = LockRecords(statePath, protected.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	raw, err = d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodeState(raw)
	if err != nil || state.Phase != "PENDING" {
		t.Fatal(state, err)
	}
	reopened, err := loadPending(ctx, d, state, true)
	if err != nil || !sameJSON(reopened.Record, p.Record) {
		t.Fatal(reopened, err)
	}
	if _, err := prepareGuardedPending(ctx, d, live, session, metadata, expect); err == nil {
		t.Fatal("pending authorized a fresh send")
	}
	candidate, err := pendingCandidate(ctx, d, *reopened)
	if err != nil || !bytes.Equal(candidate["facts.md"].Bytes, []byte("frozen")) {
		t.Fatal(candidate, err)
	}
	base, err := readBase(ctx, d, state)
	if err != nil {
		t.Fatal(err)
	}
	rev, _ := history.ParseUUID(testUUID(50))
	tx, _ := history.ParseUUID(testUUID(51))
	version, _ := history.ParseUUID(testUUID(52))
	pin := store.Pin{ID: rev, Sequence: p.Input.Base.Sequence + 1}
	digest := p.Input.Digest
	seq := p.Input.Base.Sequence
	receipt := terminalReceipt{
		Complete: true, Serving: p.Record.Authority, Original: p.Record.Authority,
		Scope: p.Input.Scope, Base: &p.Input.Base.ID,
		Outcome: store.Outcome{Status: "ACCEPTED", Reason: "ACCEPTED", Owner: p.Input.Owner, Request: p.Input.Request,
			Digest: &digest, BaseSequence: &seq, Accepted: &pin, Transaction: &tx},
	}
	entry := candidate["facts.md"].Entry
	entry.Version = version
	entries := map[string]history.Entry{"facts.md": entry}
	accepted, err := acceptedFiles(*p, receipt, pin, entries, base, candidate)
	if err != nil || !bytes.Equal(accepted["facts.md"].Bytes, []byte("frozen")) {
		t.Fatal(accepted, err)
	}
	receipt.Complete = false
	if err := validateTerminal(*p, receipt); !errors.Is(err, store.ErrUnknown) {
		t.Fatal("incomplete terminal accepted", err)
	}
	receipt.Complete = true
	receipt.Outcome.Digest = new(binding.Digest)
	if err := validateTerminal(*p, receipt); !errors.Is(err, store.ErrBindingMismatch) {
		t.Fatal("mismatched terminal accepted", err)
	}
	receipt.Outcome = store.Outcome{Status: "NOT_ACCEPTED", Reason: "RESOLVED", Owner: p.Input.Owner, Request: p.Input.Request}
	receipt.Base = nil
	if err := validateTerminal(*p, receipt); err != nil {
		t.Fatal("valid unbound barrier rejected", err)
	}
	receipt.Outcome.Request = rev
	if err := validateTerminal(*p, receipt); !errors.Is(err, store.ErrUnknown) {
		t.Fatal("other request barrier accepted", err)
	}
	if after, err := os.ReadFile(filepath.Join(livePath, "facts.md")); err != nil || string(after) != "later" {
		t.Fatal("post-freeze live edit overwritten", err)
	}
}
