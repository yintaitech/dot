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

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

func TestCheckoutIncrementalJournalCrash(t *testing.T) {
	for _, mode := range []string{"partial-log", "complete-log", "selected-cursor", "cursor-rename"} {
		t.Run(mode, func(t *testing.T) {
			h, q, live, snapshot := checkoutHostFixture(t)
			ctx := context.Background()
			fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
				return snapshot, nil
			}
			if _, err := checkoutInitial(ctx, h, q, fetch, 0); !errors.Is(err, ErrUnsafe) {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestCheckoutActionCrashChild$")
			cmd.Env = append(os.Environ(), "DOT_TEST_CHECKOUT_CRASH_REGISTRY="+h.RegistryPath, "DOT_TEST_CHECKOUT_CRASH_LIVE="+live.path, "DOT_TEST_CHECKOUT_CRASH_POINT="+mode)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("did not crash: %v: %s", err, output)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatal(exit, string(output))
			}
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			s, err := loadSelectedState(d)
			cursor := "0"
			if mode == "selected-cursor" || mode == "cursor-rename" {
				cursor = "1"
			}
			if err != nil || s.Checkout == nil || s.Checkout.Cursor != cursor {
				t.Fatal(s, err)
			}
			child, err := openChild(live, "nested")
			if err != nil {
				t.Fatal(err)
			}
			original := rootRecord(child.id)
			child.Close()
			if done, err := resumeInitialCheckout(ctx, d, live, -1); err != nil || !done {
				t.Fatal(done, err)
			}
			child, err = openChild(live, "nested")
			if err != nil {
				t.Fatal(err)
			}
			defer child.Close()
			if rootRecord(child.id) != original {
				t.Fatal("recreated directory")
			}
			s, err = loadSelectedState(d)
			if err != nil || s.Phase != "READY" || s.Cleanup != nil || s.Base.Revision != q.Revision {
				t.Fatal(s, err)
			}
			scan, err := readyScan(ctx, d, live, s.Workspace)
			if err != nil || len(scan.Changes) != 0 {
				t.Fatal(scan, err)
			}
			t.Logf("CHECKOUT_LOG_CRASH %s recovered", mode)
		})
	}
}

func TestCheckoutIncrementalJournalRejectsCorruption(t *testing.T) {
	for _, mode := range []string{"missing", "truncated-selected", "changed-selected", "extra-tail", "replaced-directory", "wrong-partial-tail", "valid-tail-no-post"} {
		t.Run(mode, func(t *testing.T) {
			h, q, live, snapshot := checkoutHostFixture(t)
			ctx := context.Background()
			fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
				return snapshot, nil
			}
			limit := 1
			if mode == "wrong-partial-tail" || mode == "valid-tail-no-post" {
				limit = 0
			}
			if _, err := checkoutInitial(ctx, h, q, fetch, limit); !errors.Is(err, ErrUnsafe) {
				t.Fatal(err)
			}
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			s, stage, _, files, err := loadCheckout(ctx, d, live)
			if err != nil {
				t.Fatal(err)
			}
			before, err := d.ReadRecord()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(stage.path, checkoutLogName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				err = os.Remove(path)
			case "truncated-selected":
				raw = raw[:len(raw)-1]
				err = os.WriteFile(path, raw, 0600)
			case "changed-selected":
				raw[10] ^= 1
				err = os.WriteFile(path, raw, 0600)
			case "extra-tail":
				raw = append(raw, 1)
				err = os.WriteFile(path, raw, 0600)
			case "replaced-directory":
				err = os.Rename(filepath.Join(live.path, "nested"), filepath.Join(stage.path, "original-directory"))
				if err == nil {
					err = os.Mkdir(filepath.Join(live.path, "nested"), 0700)
				}
			case "wrong-partial-tail":
				dir, e := applyCheckoutAction(live, stage, checkoutActions(files)[0], 0, files, false)
				if e != nil || dir == nil {
					t.Fatal(dir, e)
				}
				raw = []byte{255}
				err = os.WriteFile(path, raw, 0600)
			case "valid-tail-no-post":
				j, _, e := openCheckoutProgress(stage, s, checkoutActions(files))
				if e != nil {
					t.Fatal(e)
				}
				rec, e := checkoutLogEntry(j.hash, 0, diskRoot{"1", "2", "3"})
				j.close()
				if e != nil {
					t.Fatal(e)
				}
				raw = rec[:]
				err = os.WriteFile(path, raw, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			stage.Close()
			d.Close()
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if done, err := resumeInitialCheckout(ctx, d, live, -1); err == nil || done {
				t.Fatal("invalid journal accepted", mode)
			}
			after, err := d.ReadRecord()
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("invalid journal advanced state", err)
			}
			if _, err := os.Stat(filepath.Join(live.path, "nested/fact")); !os.IsNotExist(err) {
				t.Fatal("invalid journal installed file", err)
			}
			if mode != "missing" {
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(raw, after) {
					t.Fatal("journal evidence modified", err)
				}
			}
		})
	}
}

func TestCheckoutLegacyInlineProgress(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, 1); !errors.Is(err, ErrUnsafe) {
		t.Fatal(err)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	s, stage, _, files, err := loadCheckout(ctx, d, live)
	if err != nil {
		t.Fatal(err)
	}
	j, p, err := openCheckoutProgress(stage, s, checkoutActions(files))
	if err != nil {
		t.Fatal(err)
	}
	j.close()
	// Construct the exact old selected format, including recorded directory
	// identity, in a disposable fixture. The new reader must resume it.
	s.Checkout = &checkoutProgress{Cursor: p.Cursor, Dirs: p.Dirs}
	raw, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeProtected(stage, checkoutLogName, 0); err != nil {
		t.Fatal(err)
	}
	stage.Close()
	if err := d.ReplaceRecord(raw); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if done, err := resumeInitialCheckout(ctx, d, live, -1); err != nil || !done {
		t.Fatal(done, err)
	}
	s, err = loadSelectedState(d)
	if err != nil || s.Phase != "READY" || s.Base.Revision != q.Revision {
		t.Fatal(s, err)
	}
}

// Crash after the READY rename, before cleanup. Retrying cleanup must
// validate the still-present journal, and also support the exact prefix of
// cleanup where that journal has already been durably removed.
func TestCheckoutIncrementalJournalReadyCleanup(t *testing.T) {
	for _, mode := range []string{"retained", "already-removed", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			h, q, live, snapshot := checkoutHostFixture(t)
			ctx := context.Background()
			fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
				return snapshot, nil
			}
			if _, err := checkoutInitial(ctx, h, q, fetch, 1); !errors.Is(err, ErrUnsafe) {
				t.Fatal(err)
			}
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			renames := 0
			d.replaceStep = func(name string, action func() error) error {
				if err := action(); err != nil {
					return err
				}
				if name == "rename" {
					renames++
					if renames == 2 {
						return errors.New("interrupt after READY rename")
					}
				}
				return nil
			}
			if done, err := resumeInitialCheckout(ctx, d, live, -1); err == nil || done {
				t.Fatal("expected pre-cleanup interruption", done, err)
			}
			d.Close()
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			s, err := loadSelectedState(d)
			if err != nil || s.Phase != "READY" || s.Cleanup == nil || s.Cleanup.Progress == nil || s.Base.Revision != q.Revision {
				t.Fatal(s, err)
			}
			stage, err := openChild(d.root, "checkout")
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "already-removed":
				raw, e := d.ReadRecord()
				if e != nil {
					t.Fatal(e)
				}
				if e = d.syncSelectedRecord(raw); e != nil {
					t.Fatal(e)
				}
				if e = removeProtected(stage, checkoutLogName, 0); e != nil {
					t.Fatal(e)
				}
			case "corrupt":
				path := filepath.Join(stage.path, checkoutLogName)
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				raw[9] ^= 1
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			}
			stage.Close()
			err = finishUpdateCleanup(ctx, d, s)
			if mode == "corrupt" {
				if err == nil {
					t.Fatal("corrupt cleanup journal discarded")
				}
				s, e := loadSelectedState(d)
				if e != nil || s.Cleanup == nil {
					t.Fatal(s, e)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err = loadSelectedState(d)
			if err != nil || s.Cleanup != nil || s.Base.Revision != q.Revision {
				t.Fatal(s, err)
			}
			if err := absentUpdatePath(d.root, "checkout"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Kill after the immutable target, checkout intent and new journal are
// durable but before selecting MATERIALIZING. The next invocation must
// discover the staged log (not the generation directory's listing).
func TestCheckoutIntentBeforeSelectionCrashChild(t *testing.T) {
	registry := os.Getenv("DOT_TEST_CHECKOUT_INTENT_REGISTRY")
	if registry == "" {
		return
	}
	regID, err := ObserveRoot(registry)
	if err != nil {
		t.Fatal(err)
	}
	root := os.Getenv("DOT_TEST_CHECKOUT_INTENT_LIVE")
	id, err := ObserveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	live, err := OpenRoot(root, id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	d, err := openInitialCheckout(registry, regID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pin, _ := history.ParseUUID(testUUID(20))
	repo, _ := history.ParseUUID(testUUID(1))
	strand, _ := history.ParseUUID(testUUID(2))
	asset, _ := history.ParseUUID(testUUID(21))
	version, _ := history.ParseUUID(testUUID(22))
	data := []byte("verified bytes")
	entry := history.Entry{Asset: asset, Version: version, Content: history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}}
	files := map[string]store.File{"nested/fact": {Entry: entry, Bytes: data}}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 1, map[string]history.Entry{"nested/fact": entry})
	if err != nil {
		t.Fatal(err)
	}
	d.replaceStep = func(name string, action func() error) error {
		if name == "rename" {
			return unix.Kill(os.Getpid(), unix.SIGKILL)
		}
		return action()
	}
	if err := beginInitialCheckout(context.Background(), d, live, pin, 1, digest, files); err != nil {
		t.Fatal(err)
	}
	t.Fatal("expected SIGKILL before MATERIALIZING selection")
}

func TestCheckoutIntentBeforeSelectionCrashRecovery(t *testing.T) {
	h, q, live, _ := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return wire.SnapshotData{}, errors.New("unexpected re-fetch")
	}
	// Reserve/register exact INITIALIZING workspace, with no target fetched.
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err == nil {
		t.Fatal("expected initial fetch failure")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCheckoutIntentBeforeSelectionCrashChild$")
	cmd.Env = append(os.Environ(), "DOT_TEST_CHECKOUT_INTENT_REGISTRY="+h.RegistryPath, "DOT_TEST_CHECKOUT_INTENT_LIVE="+live.path)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("did not crash: %v: %s", err, output)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal(exit, string(output))
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	s, err := loadSelectedState(d)
	if err != nil || s.Phase != "INITIALIZING" || s.Checkout != nil {
		d.Close()
		t.Fatal(s, err)
	}
	stage, err := openChild(d.root, "checkout")
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	names, err := stage.List(".", 2)
	if err != nil || len(names) != 2 || names[0] != checkoutLogName || names[1] != "intent" {
		t.Fatal(names, err)
	}
	stage.Close()
	d.Close()
	if _, err := live.List(".", 0); err != nil {
		t.Fatal("unexpected live contents", err)
	}
	// The staged exact pin is reused: this fetch always fails if called.
	got, err := checkoutInitial(ctx, h, q, fetch, -1)
	if err != nil || got.Revision != q.Revision || got.Count != 1 {
		t.Fatal(got, err)
	}
	b, err := os.ReadFile(filepath.Join(live.path, "nested/fact"))
	if err != nil || string(b) != "verified bytes" {
		t.Fatal(b, err)
	}
	t.Log("CHECKOUT_LOG_CRASH before-materializing-selection recovered original pin without remote re-fetch")
}
