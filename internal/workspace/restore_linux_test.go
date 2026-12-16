//go:build linux

package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
)

func TestRestoreRecoverPinnedPlanWithoutRewritingBase(t *testing.T) {
	ctx := context.Background()
	livePath, live := fixtureRoot(t)
	slotPath, slot := fixtureRoot(t)
	s, manifest := readyFixture(livePath, live.id)
	s.Version = 2
	s.RootPath = filepath.Base(livePath)
	s.KnownHead = &wire.LogPin{RevisionID: s.Base.Revision, Sequence: s.Base.Sequence}
	gen := filepath.Join(slotPath, "generations", s.Base.Generation.ID)
	if err := os.MkdirAll(filepath.Join(gen, "files"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	record, err := encodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string][]byte{
		filepath.Join(slotPath, "lock"):         nil,
		filepath.Join(slotPath, "state"):        record,
		filepath.Join(gen, "manifest"):          manifest,
		filepath.Join(gen, "files", "facts.md"): []byte("old"),
		filepath.Join(livePath, "facts.md"):     []byte("unsubmitted"),
		filepath.Join(livePath, "draft.md"):     []byte("added"),
	} {
		if err = os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := LockRecords(slotPath, slot.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = beginTransition(ctx, d, live, [16]byte{}, 0, [32]byte{}, nil, true); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeUpdate(ctx, d, live, -1); done || !errors.Is(err, ErrUnsafe) {
		t.Fatal("ordinary update adopted restore", done, err)
	}
	if done, err := resumeTransition(ctx, d, live, 1, true); done || err != nil {
		t.Fatal(done, err)
	}
	later := filepath.Join(livePath, "later.md")
	if err = os.WriteFile(later, []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeTransition(ctx, d, live, -1, true); done || !errors.Is(err, ErrUnsafe) {
		t.Fatal("later edit was not rejected", done, err)
	}
	if got, err := os.ReadFile(later); err != nil || string(got) != "later" {
		t.Fatal("later file changed", err)
	}
	if err = os.Remove(later); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeTransition(ctx, d, live, -1, true); !done || err != nil {
		t.Fatal(done, err)
	}
	got, err := d.ReadRecord()
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("original Base/state changed", err)
	}
	if got, err := os.ReadFile(filepath.Join(livePath, "facts.md")); err != nil || string(got) != "old" {
		t.Fatal("tracked content not restored", err)
	}
	if _, err = os.Stat(filepath.Join(livePath, "draft.md")); !os.IsNotExist(err) {
		t.Fatal("added file retained", err)
	}
}
