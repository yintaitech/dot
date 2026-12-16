//go:build linux

package sshtransport

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// t.TempDir's final directory is not guaranteed to have mode 0700.
// Create an explicitly private child, just as the trusted host does.
func privateTransferFixture(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp(t.TempDir(), "private-stage-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestTransferScratchCrashChild(t *testing.T) {
	parent := os.Getenv("DOT_TEST_TRANSFER_CRASH_ROOT")
	if parent == "" {
		return
	}
	dir, release, err := newTransferScratch(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog"), []byte("partial catalogue"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	t.Fatal("SIGKILL did not terminate child")
}

func TestTransferScratchReclaimsCrashWithoutTouchingActive(t *testing.T) {
	root := privateTransferFixture(t)
	active, release, err := newTransferScratch(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(filepath.Join(active, "known_hosts"), []byte("active"), 0600); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(root, "dot-commit-123")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTransferScratchCrashChild$")
	cmd.Env = append(os.Environ(), "DOT_TEST_TRANSFER_CRASH_ROOT="+root)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("expected killed child: %v: %s", err, output)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("unexpected child status: %v: %s", exit, output)
	}
	names, err := os.ReadDir(root)
	if err != nil || len(names) != 3 {
		t.Fatal("expected active, abandoned, legacy", names, err)
	}
	next, done, err := newTransferScratch(root)
	if err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := os.Stat(next); !os.IsNotExist(err) {
		t.Fatal("ordinary cleanup failed", err)
	}
	names, err = os.ReadDir(root)
	if err != nil || len(names) != 2 {
		t.Fatal("abandoned scratch not reclaimed", names, err)
	}
	if b, err := os.ReadFile(filepath.Join(active, "known_hosts")); err != nil || string(b) != "active" {
		t.Fatal("active lease disturbed", b, err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("legacy directory removed", err)
	}
}

func TestTransferScratchPreservesUnknownEvidence(t *testing.T) {
	for _, kind := range []string{"unknown", "symlink", "hardlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			root := privateTransferFixture(t)
			// Positive control: this exact stage root is otherwise usable.
			_, release, err := newTransferScratch(root)
			if err != nil {
				t.Fatal("invalid fixture stage", err)
			}
			release()
			dir := filepath.Join(root, transferPrefix+strings.Repeat("a", 32))
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(root, "outside")
			if err := os.WriteFile(outside, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "known_hosts")
			switch kind {
			case "unknown":
				path = filepath.Join(dir, "unknown")
				err = os.WriteFile(path, []byte("preserve"), 0600)
			case "symlink":
				err = os.Symlink(outside, path)
			case "hardlink":
				err = os.Link(outside, path)
			case "directory":
				err = os.Mkdir(path, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, release, err := newTransferScratch(root); err == nil {
				release()
				t.Fatal("unexpected artifact accepted")
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatal("unexpected artifact removed", err)
			}
			if b, err := os.ReadFile(outside); err != nil || string(b) != "preserve" {
				t.Fatal("external bytes changed", b, err)
			}
		})
	}
}

func TestTransferScratchRejectsPublicStage(t *testing.T) {
	root := privateTransferFixture(t)
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if _, release, err := newTransferScratch(root); err == nil {
		release()
		t.Fatal("public stage accepted")
	}
}
