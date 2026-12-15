//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// Run only as a disposable test subprocess, using the actual selected
// checkout journal and local action implementation. No product trigger.
func TestCheckoutActionCrashChild(t *testing.T) {
	registry := os.Getenv("DOT_TEST_CHECKOUT_CRASH_REGISTRY")
	if registry == "" {
		return
	}
	regID, err := ObserveRoot(registry)
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("DOT_TEST_CHECKOUT_CRASH_LIVE")
	id, err := ObserveRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	live, err := OpenRoot(path, id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	d, err := openInitialCheckout(registry, regID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	s, stage, _, files, err := loadCheckout(ctx, d, live)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	actions := checkoutActions(files)
	n, ok := parseDecimal(s.Checkout.Cursor)
	if !ok || n >= uint64(len(actions)) {
		t.Fatal("invalid checkout crash cursor", n)
	}
	journal, progress, err := openCheckoutProgress(stage, s, actions)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.close()
	post, err := verifyCheckoutPrefix(ctx, live, actions, files, progress)
	if err != nil || post {
		t.Fatal("expected precondition", post, err)
	}
	dir, err := applyCheckoutAction(live, stage, actions[n], int(n), files, false)
	if err != nil {
		t.Fatal(err)
	}
	mode := os.Getenv("DOT_TEST_CHECKOUT_CRASH_POINT")
	if mode != "" {
		if dir == nil || journal == nil {
			t.Fatal("expected logged directory action")
		}
		switch mode {
		case "partial-log":
			rec, err := checkoutLogEntry(journal.hash, n, *dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := journal.f.WriteAt(rec[:19], int64(n)*checkoutLogEntryBytes); err != nil {
				t.Fatal(err)
			}
			if err := journal.f.Sync(); err != nil {
				t.Fatal(err)
			}
		case "complete-log", "selected-cursor", "cursor-rename":
			if err := journal.appendDir(n, *dir); err != nil {
				t.Fatal(err)
			}
			if mode == "selected-cursor" || mode == "cursor-rename" {
				s.Checkout.Cursor = decimalText(n + 1)
				digest := journal.digest()
				s.Checkout.Log = &digest
				raw, err := encodeState(s)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "cursor-rename" {
					d.replaceStep = func(name string, action func() error) error {
						if err := action(); err != nil {
							return err
						}
						if name == "rename" {
							return unix.Kill(os.Getpid(), unix.SIGKILL)
						}
						return nil
					}
				}
				if err := d.ReplaceRecord(raw); err != nil {
					t.Fatal(err)
				}
			}
		default:
			t.Fatal("unknown fault point")
		}
	}
	if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	t.Fatal("SIGKILL did not terminate child")
}

func TestCheckoutEveryActionCrashBeforeCursor(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	calls := 0
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		calls++
		return snapshot, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, 0); !errors.Is(err, ErrUnsafe) || calls != 1 {
		t.Fatal("expected durable intent without live actions", err, calls)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	_, stage, _, files, err := loadCheckout(ctx, d, live)
	if err != nil {
		t.Fatal(err)
	}
	stage.Close()
	actions := checkoutActions(files)
	if len(actions) != 2 || !actions[0].Dir || actions[1].Dir {
		t.Fatal("fixture must exercise directory and file actions", actions)
	}
	for i, action := range actions {
		d.Close()
		cmd := exec.Command(os.Args[0], "-test.run=^TestCheckoutActionCrashChild$")
		cmd.Env = append(os.Environ(),
			"DOT_TEST_CHECKOUT_CRASH_REGISTRY="+h.RegistryPath,
			"DOT_TEST_CHECKOUT_CRASH_LIVE="+live.path,
		)
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("action %d did not crash: %v: %s", i, err, output)
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("unexpected child status: %v: %s", exit, output)
		}
		d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
		if err != nil {
			t.Fatal(err)
		}
		s, err := loadSelectedState(d)
		if err != nil || s.Phase != "MATERIALIZING" || s.Checkout == nil ||
			s.Checkout.Cursor != decimalText(uint64(i)) {
			t.Fatal("crashed child advanced cursor", s, err)
		}
		// Capture directory identity before publishing its cursor.
		var created diskRoot
		if action.Dir {
			child, err := openChild(live, action.Path)
			if err != nil {
				t.Fatal(err)
			}
			created = rootRecord(child.id)
			child.Close()
		}
		done, err := resumeInitialCheckout(ctx, d, live, 1)
		if err != nil || done != (i == len(actions)-1) {
			t.Fatalf("replay action %d: done=%v err=%v", i, done, err)
		}
		if action.Dir {
			s, stage, _, files, err := loadCheckout(ctx, d, live)
			if err != nil {
				t.Fatal(err)
			}
			j, p, err := openCheckoutProgress(stage, s, checkoutActions(files))
			if err != nil {
				t.Fatal(err)
			}
			j.close()
			stage.Close()
			if len(p.Dirs) != 1 || p.Dirs[0] != created || len(s.Checkout.Dirs) != 0 {
				t.Fatal("directory identity changed or state grew", p, s.Checkout)
			}
		}
		t.Logf("CHECKOUT_ACTION_CRASH %d %s recovered", i, action.Path)
	}
	s, err := loadSelectedState(d)
	if err != nil || s.Phase != "READY" || s.Base == nil || s.Base.Revision != q.Revision ||
		s.Checkout != nil || s.Cleanup != nil || calls != 1 {
		t.Fatal(s, err, calls)
	}
	scan, err := readyScan(ctx, d, live, s.Workspace)
	if err != nil || len(scan.Changes) != 0 {
		t.Fatal(scan, err)
	}
	b, err := os.ReadFile(filepath.Join(live.path, "nested/fact"))
	if err != nil || string(b) != "verified bytes" {
		t.Fatal(b, err)
	}
}

func TestCheckoutRetainedInstallTemp(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		name := "exact"
		if corrupt {
			name = "corrupt"
		}
		t.Run(name, func(t *testing.T) {
			h, q, live, snapshot := checkoutHostFixture(t)
			ctx := context.Background()
			fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
				return snapshot, nil
			}
			if _, err := checkoutInitial(ctx, h, q, fetch, 1); !errors.Is(err, ErrUnsafe) {
				t.Fatal("expected interrupted checkout", err)
			}
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if d != nil {
					d.Close()
				}
			}()
			s, stage, _, files, err := loadCheckout(ctx, d, live)
			if err != nil {
				t.Fatal(err)
			}
			if s.Checkout.Cursor != "1" {
				stage.Close()
				t.Fatal("unexpected cursor", s.Checkout)
			}
			data := files["nested/fact"].Bytes
			if corrupt {
				data = []byte("partial")
			}
			temp := filepath.Join(stage.path, "install-1")
			if err := os.WriteFile(temp, data, 0600); err != nil {
				stage.Close()
				t.Fatal(err)
			}
			stage.Close()
			d.Close()
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			done, err := resumeInitialCheckout(ctx, d, live, -1)
			if corrupt {
				if err == nil || done {
					t.Fatal("corrupt temp accepted")
				}
				if _, err := os.Stat(filepath.Join(live.path, "nested/fact")); !os.IsNotExist(err) {
					t.Fatal("corrupt bytes installed", err)
				}
				if got, err := os.ReadFile(temp); err != nil || string(got) != "partial" {
					t.Fatal("corrupt evidence discarded", got, err)
				}
				s, err := loadSelectedState(d)
				if err != nil || s.Phase != "MATERIALIZING" || s.Checkout == nil || s.Checkout.Cursor != "1" {
					t.Fatal("corruption advanced state", s, err)
				}
				return
			}
			if err != nil || !done {
				t.Fatal(done, err)
			}
			s, err = loadSelectedState(d)
			if err != nil || s.Phase != "READY" || s.Base == nil || s.Base.Revision != q.Revision {
				t.Fatal(s, err)
			}
			if err := absentUpdatePath(d.root, "checkout"); err != nil {
				t.Fatal(err)
			}
			if _, err := history.ParseUUID(s.Base.Revision); err != nil {
				t.Fatal(err)
			}
		})
	}
}
