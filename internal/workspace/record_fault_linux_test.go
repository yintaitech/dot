//go:build linux

package workspace

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func initRecordFaultFixture(t *testing.T) (string, *Root) {
	t.Helper()
	dir, root := fixtureRoot(t)
	raw, err := encodeRecord([]byte("old"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"lock": nil, "state": raw} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, root
}

func checkSelectedRecord(t *testing.T, dir string, root *Root, want string) {
	t.Helper()
	d, err := LockRecords(dir, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.ReadRecord()
	if err != nil || !bytes.Equal(got, []byte(want)) {
		t.Fatalf("selected = %q, err = %v, want %q", got, err, want)
	}
	if err := d.syncSelectedRecord(got); err != nil {
		t.Fatal(err)
	}
}

func TestRecordBoundaryErrors(t *testing.T) {
	for _, boundary := range []string{"write", "file-sync", "rename", "dir-sync"} {
		t.Run(boundary, func(t *testing.T) {
			dir, root := initRecordFaultFixture(t)
			d, err := LockRecords(dir, root.id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			hit := false
			err = d.replaceRecord([]byte("new"), func(name string, action func() error) error {
				if name == boundary {
					hit = true
					return unix.EIO
				}
				return action()
			})
			if !hit || !errors.Is(err, unix.EIO) {
				t.Fatal("injected error not propagated", hit, err)
			}
			want := "old"
			if boundary == "dir-sync" {
				want = "new"
			}
			if boundary == "rename" || boundary == "dir-sync" {
				if err := d.ReplaceRecord([]byte("forbidden")); err == nil {
					t.Fatal("uncertain handle authorized mutation")
				}
			}
			d.Close()
			checkSelectedRecord(t, dir, root, want)
		})
	}
	for _, boundary := range []string{"file-sync", "dir-sync"} {
		t.Run("recovery-"+boundary, func(t *testing.T) {
			dir, root := initRecordFaultFixture(t)
			d, err := LockRecords(dir, root.id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			hit := false
			err = d.syncSelectedRecordSteps([]byte("old"), func(name string, action func() error) error {
				if name == boundary {
					hit = true
					return unix.EIO
				}
				return action()
			})
			if !hit || !errors.Is(err, unix.EIO) {
				t.Fatal("recovery failure not propagated", hit, err)
			}
			if err := d.ReplaceRecord([]byte("forbidden")); err == nil {
				t.Fatal("failed recovery authorized mutation")
			}
			d.Close()
			checkSelectedRecord(t, dir, root, "old")
		})
	}
}

// TestRecordCrashChild runs only in the disposable fixture subprocess. The
// production executable has no crash trigger. The targeted syscall completes
// before SIGKILL, which bypasses defers and releases the lock through the OS.
func TestRecordCrashChild(t *testing.T) {
	dir := os.Getenv("DOT_TEST_RECORD_CRASH_DIR")
	if dir == "" {
		return
	}
	id, err := ObserveRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := LockRecords(dir, id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	boundary := os.Getenv("DOT_TEST_RECORD_CRASH_BOUNDARY")
	step := func(name string, action func() error) error {
		if err := action(); err != nil {
			return err
		}
		if name == boundary {
			if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
				return err
			}
			t.Fatal("SIGKILL did not terminate child")
		}
		return nil
	}
	if os.Getenv("DOT_TEST_RECORD_CRASH_MODE") == "recover" {
		err = d.syncSelectedRecordSteps([]byte(os.Getenv("DOT_TEST_RECORD_SELECTED")), step)
	} else {
		err = d.replaceRecord([]byte("new"), step)
	}
	t.Fatal("crash boundary not reached", err)
}

func killRecordChild(t *testing.T, dir, mode, boundary, selected string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecordCrashChild$")
	cmd.Env = append(os.Environ(),
		"DOT_TEST_RECORD_CRASH_DIR="+dir,
		"DOT_TEST_RECORD_CRASH_MODE="+mode,
		"DOT_TEST_RECORD_CRASH_BOUNDARY="+boundary,
		"DOT_TEST_RECORD_SELECTED="+selected,
	)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("expected killed child, got %v: %s", err, output)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("unexpected child status %v: %s", exit, output)
	}
}

func TestRecordBoundaryProcessCrash(t *testing.T) {
	for _, boundary := range []string{"write", "file-sync", "rename", "dir-sync"} {
		t.Run(boundary, func(t *testing.T) {
			dir, root := initRecordFaultFixture(t)
			killRecordChild(t, dir, "replace", boundary, "")
			want := "old"
			if boundary == "rename" || boundary == "dir-sync" {
				want = "new"
			}
			// A restart itself can crash; prove the same record is selected
			// after each interruption and the lock is acquired again.
			killRecordChild(t, dir, "recover", "file-sync", want)
			killRecordChild(t, dir, "recover", "dir-sync", want)
			checkSelectedRecord(t, dir, root, want)
		})
	}
}
