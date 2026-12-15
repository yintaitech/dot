//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

func readyRecordTempFixture(t *testing.T) (CheckoutHost, *Root, *RecordDir, stateRecord) {
	t.Helper()
	h, q, live, snapshot := checkoutHostFixture(t)
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
	}
	if _, err := checkoutInitial(context.Background(), h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	return h, live, d, s
}

func TestReadyRecordTempReclaimAfterCrash(t *testing.T) {
	h, live, d, _ := readyRecordTempFixture(t)
	selected, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	dir := d.root.path
	d.Close()
	// Exercise the actual low-level replacement crash; the bytes in
	// its unselected temp are not used as workspace state.
	killRecordChild(t, dir, "replace", "file-sync", "")
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, n := range names {
		if recordTempName(n.Name()) {
			count++
		}
	}
	if count != 1 {
		t.Fatal("expected one abandoned record temp", count)
	}
	d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := reclaimReadyRecordTemps(context.Background(), d, s); err != nil {
		t.Fatal(err)
	}
	after, err := d.ReadRecord()
	if err != nil || string(after) != string(selected) {
		t.Fatal("selected state changed", err)
	}
	names, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if recordTempName(n.Name()) {
			t.Fatal("abandoned record temp retained", n.Name())
		}
	}
	if err := reclaimReadyRecordTemps(context.Background(), d, s); err != nil {
		t.Fatal("repeat cleanup", err)
	}
}

func TestReadyRecordTempPreservesAmbiguousEntries(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "directory", "oversized", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			_, live, d, s := readyRecordTempFixture(t)
			dir := d.root.path
			valid := filepath.Join(dir, "state-tmp-"+strings.Repeat("a", 32))
			if err := os.WriteFile(valid, []byte("partial"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "state-tmp-"+strings.Repeat("b", 32))
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(filepath.Join(live.path, "nested/fact"), path)
			case "hardlink":
				err = os.Link(filepath.Join(live.path, "nested/fact"), path)
			case "directory":
				err = os.Mkdir(path, 0700)
			case "oversized":
				var f *os.File
				f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err == nil {
					err = f.Truncate(maxRecord + 41)
					f.Close()
				}
			case "unknown":
				path = filepath.Join(dir, "state-tmp-unknown")
				err = os.WriteFile(path, []byte("preserve"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			err = reclaimReadyRecordTemps(context.Background(), d, s)
			if kind != "unknown" && err == nil {
				t.Fatal("unsafe candidate not blocked")
			}
			for _, n := range []string{valid, path} {
				if _, err := os.Lstat(n); err != nil {
					t.Fatal("ambiguous evidence removed", n, err)
				}
			}
		})
	}
}

func TestPendingPublicationENOSPCPreservesOriginalArtifacts(t *testing.T) {
	_, live, d, s := readyRecordTempFixture(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(live.path, "nested/fact"), []byte("approved"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	s, err = loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	meta := binding.Metadata([]byte("review"), nil)
	expect := binding.InputDigest(binding.Hash(v.Descriptor), meta)
	hit := false
	d.replaceStep = func(name string, action func() error) error {
		if name == "write" {
			hit = true
			return unix.ENOSPC
		}
		return action()
	}
	session := sessionAssociation{Authority: s.Authority, Principal: s.Principal}
	if p, err := prepareGuardedPending(ctx, d, live, session, meta, expect); p != nil || !errors.Is(err, unix.ENOSPC) || !hit {
		t.Fatal("failed publication yielded upload permission", p, err, hit)
	}
	d.replaceStep = nil
	after, err := d.ReadRecord()
	if err != nil || string(after) != string(selected) {
		t.Fatal("selected READY altered", err)
	}
	dir := filepath.Join(d.root.path, "pending", v.Package.Request)
	for _, name := range []string{"descriptor", "manifest", "metadata"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal("pending evidence lost", err)
		}
	}
	// A subsequent preparation or temp cleanup must not delete or
	// reinterpret the orphaned request as a new send.
	if _, err := prepareGuardedPending(ctx, d, live, session, meta, expect); err == nil {
		t.Fatal("orphan pending allowed a new send")
	}
	if err := reclaimReadyRecordTemps(ctx, d, s); err == nil {
		t.Fatal("cleanup allowed unresolved pending artifact")
	}
	if b, err := os.ReadFile(filepath.Join(live.path, "nested/fact")); err != nil || string(b) != "approved" {
		t.Fatal("live bytes changed", b, err)
	}
}
