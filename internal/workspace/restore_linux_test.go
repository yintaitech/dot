//go:build linux

package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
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
	defer func() { d.Close() }()
	d.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestoreStageCrashChild$")
	cmd.Env = append(os.Environ(), "DOT_TEST_RESTORE_SLOT="+slotPath)
	childOutput, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Sys().(syscall.WaitStatus).Signaled() || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("stage crash did not SIGKILL: %v %s", err, childOutput)
	}
	d, err = LockRecords(slotPath, slot.id, true)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(guardRestoreStage(d), ErrUnsafe) {
		t.Fatal("mutation guard bypassed build stage")
	}
	if _, err = localFreeze(ctx, d, live, s.Workspace); !errors.Is(err, ErrUnsafe) {
		t.Fatal("freeze bypassed stage", err)
	}
	if _, err = updateSelected(ctx, d, live, s, CheckoutHost{}, CheckoutSelection{}, nil, -1); !errors.Is(err, ErrUnsafe) {
		t.Fatal("update bypassed stage", err)
	}
	orphan := filepath.Join(slotPath, "restore")
	foreign := filepath.Join(orphan, "foreign")
	if err = os.WriteFile(foreign, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = reclaimIncompleteRestore(ctx, d, s); !errors.Is(err, ErrUnsafe) {
		t.Fatal("foreign file accepted", err)
	}
	if b, e := os.ReadFile(filepath.Join(orphan, restoreIntentDraft)); e != nil || string(b) != "partial" {
		t.Fatal("unsafe cleanup changed draft", e)
	}
	if err = os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	// Simulate a prior cleanup interruption after one bounded unlink.
	if err = os.Remove(filepath.Join(orphan, "dir-0")); err != nil {
		t.Fatal(err)
	}
	if err = reclaimIncompleteRestore(ctx, d, s); err != nil {
		t.Fatal(err)
	}
	if err = guardRestoreStage(d); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(filepath.Join(livePath, "facts.md")); e != nil || string(b) != "unsubmitted" {
		t.Fatal("unselected cleanup touched live bytes", e)
	}
	unselected := errors.New("cut after complete intent before state selection")
	d.replaceStep = func(step string, action func() error) error {
		if step == "rename" {
			return unselected
		}
		return action()
	}
	if err = beginTransition(ctx, d, live, [16]byte{}, 0, [32]byte{}, nil, true); !errors.Is(err, unselected) {
		t.Fatal(err)
	}
	d.Close()
	d, err = LockRecords(slotPath, slot.id, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = reclaimIncompleteRestore(ctx, d, s); err != nil {
		t.Fatal("complete intent must be retained", err)
	}
	if selected, err := recoverStagedTransition(ctx, d, live, s, s.Base.Revision, true); !selected || err != nil {
		t.Fatal("exact complete intent did not resume", selected, err)
	}
	if done, err := resumeUpdate(ctx, d, live, -1); done || !errors.Is(err, ErrUnsafe) {
		t.Fatal("ordinary update adopted restore", done, err)
	}
	selected, stage, in, target, err := loadUpdate(ctx, d, live)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := updateExpected(in, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = applyUpdateAction(live, stage, nodes, in.Plan.Actions[0], 0, target, false)
	stage.Close()
	if err != nil {
		t.Fatal(err)
	}
	if *selected.UpdateCursor != "0" {
		t.Fatal("invalid before-cursor cut")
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
	cut := errors.New("injected cut after READY durability")
	var published int
	d.replaceStep = func(step string, action func() error) error {
		if err := action(); err != nil {
			return err
		}
		if step == "dir-sync" {
			published++
			if published == len(in.Plan.Actions) {
				return cut
			}
		}
		return nil
	}
	if done, err := resumeTransition(ctx, d, live, -1, true); done || !errors.Is(err, cut) {
		t.Fatal(done, err)
	}
	d.Close()
	d, err = LockRecords(slotPath, slot.id, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err = loadSelectedState(d)
	if err != nil || s.Phase != "READY" || s.Cleanup == nil || s.Cleanup.Kind != "restore" {
		t.Fatal("READY cleanup not selected", s, err)
	}
	if err = finishUpdateCleanup(ctx, d, s); err != nil {
		t.Fatal(err)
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

func TestRestoreStageCrashChild(t *testing.T) {
	slot := os.Getenv("DOT_TEST_RESTORE_SLOT")
	if slot == "" {
		return
	}
	id, err := ObserveRoot(slot)
	if err != nil {
		t.Fatal(err)
	}
	d, err := LockRecords(slot, id, true)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := mkdirGeneration(d.root, "restore")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := mkdirGeneration(stage, "dir-0")
	if err != nil {
		t.Fatal(err)
	}
	dir.Close()
	if err = os.WriteFile(filepath.Join(stage.path, restoreIntentDraft), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	t.Fatal("SIGKILL did not terminate child")
}

func TestRestorePlanRejectsUnsafeCollisions(t *testing.T) {
	for i, kind := range []string{"symlink", "hardlink", "ignored child"} {
		t.Run(kind, func(t *testing.T) {
			path, live := fixtureRoot(t)
			tracked := filepath.Join(path, "facts.md")
			base := map[string]store.File{"facts.md": updateFile(51, "base"), ".dotignore": updateFile(52, "**/*.tmp\n")}
			if err := os.WriteFile(filepath.Join(path, ".dotignore"), base[".dotignore"].Bytes, 0600); err != nil {
				t.Fatal(err)
			}
			// Do not rely on any external file or repository.
			peerPath, _ := fixtureRoot(t) // same ext4 fixture, not the runner /tmp mount
			original := filepath.Join(peerPath, "original")
			if err := os.WriteFile(original, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(original, tracked)
			case "hardlink":
				err = os.Link(original, tracked)
			default:
				err = os.Mkdir(tracked, 0700)
				if err == nil {
					err = os.WriteFile(filepath.Join(tracked, "retain.tmp"), []byte("preserve"), 0600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = planRestore(context.Background(), live, stateRecord{}, base); err == nil {
				t.Fatalf("case %d planned unsafe restore", i)
			}
			if _, err = os.Lstat(tracked); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(original); err != nil || string(got) != "preserve" {
				t.Fatal("damaged target", err)
			}
		})
	}
}
