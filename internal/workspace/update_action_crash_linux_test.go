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
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// The disposable subprocess executes exactly one live action against
// the selected durable journal and dies before publishing its cursor.
func TestUpdateActionCrashChild(t *testing.T) {
	registry := os.Getenv("DOT_TEST_UPDATE_CRASH_REGISTRY")
	if registry == "" {
		return
	}
	regID, err := ObserveRoot(registry)
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("DOT_TEST_UPDATE_CRASH_LIVE")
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
	s, stage, in, target, err := loadUpdate(context.Background(), d, live)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	n, ok := parseDecimal(*s.UpdateCursor)
	if !ok || n >= uint64(len(in.Plan.Actions)) {
		t.Fatal("invalid crash cursor", n)
	}
	nodes, err := updateExpected(in, int(n))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyUpdateTree(context.Background(), live, nodes); err != nil {
		t.Fatal(err)
	}
	if err := applyUpdateAction(live, stage, nodes, in.Plan.Actions[n], int(n), target, false); err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	t.Fatal("SIGKILL did not terminate child")
}

func TestUpdateEveryActionCrashBeforeCursor(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	// An unrelated empty directory must not be pruned.
	preserved := filepath.Join(live.path, "unrelated-empty")
	if err := os.Mkdir(preserved, 0700); err != nil {
		t.Fatal(err)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { d.Close() }()
	pin, _ := history.ParseUUID(testUUID(60))
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	target := map[string]store.File{
		"nested":        updateFile(61, "converted"),
		"new/deep/file": updateFile(62, "added"),
	}
	entries := map[string]history.Entry{}
	for p, f := range target {
		entries[p] = f.Entry
	}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := beginUpdate(ctx, d, live, pin, 2, digest, target); err != nil {
		t.Fatal(err)
	}
	_, stage, in, _, err := loadUpdate(ctx, d, live)
	if err != nil {
		t.Fatal(err)
	}
	stage.Close()
	kinds := map[string]bool{}
	for i, action := range in.Plan.Actions {
		kinds[action.Kind] = true
		d.Close()
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpdateActionCrashChild$")
		cmd.Env = append(os.Environ(),
			"DOT_TEST_UPDATE_CRASH_REGISTRY="+h.RegistryPath,
			"DOT_TEST_UPDATE_CRASH_LIVE="+live.path,
		)
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("action %d %s did not crash: %v: %s", i, action.Kind, err, output)
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("action %d %s unexpected child status: %v: %s", i, action.Kind, exit, output)
		}
		d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
		if err != nil {
			t.Fatal(err)
		}
		s, err := loadSelectedState(d)
		if err != nil || s.Phase != "MATERIALIZING" || s.UpdateCursor == nil ||
			*s.UpdateCursor != decimalText(uint64(i)) {
			t.Fatal("cursor published by crashed child", s, err)
		}
		done, err := resumeUpdate(ctx, d, live, 1)
		if err != nil || done != (i == len(in.Plan.Actions)-1) {
			t.Fatalf("replay action %d %s: done=%v err=%v", i, action.Kind, done, err)
		}
		t.Logf("UPDATE_ACTION_CRASH %d %s %s recovered", i, action.Kind, action.Path)
	}
	for _, kind := range []string{"DELETE", "RMDIR", "MKDIR", "INSTALL"} {
		if !kinds[kind] {
			t.Fatal("missing action kind", kind)
		}
	}
	s, err := loadSelectedState(d)
	if err != nil || s.Phase != "READY" || s.Base == nil ||
		s.Base.Revision != uuidText(pin) || s.UpdateCursor != nil || s.Cleanup != nil {
		t.Fatal(s, err)
	}
	for p, f := range target {
		b, err := os.ReadFile(filepath.Join(live.path, p))
		if err != nil || string(b) != string(f.Bytes) {
			t.Fatal(p, b, err)
		}
	}
	if st, err := os.Stat(preserved); err != nil || !st.IsDir() {
		t.Fatal("unrelated directory not preserved", err)
	}
	scan, err := readyScan(ctx, d, live, s.Workspace)
	if err != nil || len(scan.Changes) != 0 {
		t.Fatal(scan, err)
	}
}
