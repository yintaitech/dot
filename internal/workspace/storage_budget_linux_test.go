//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

func TestProtectedCapacityExactBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string

		used, add, free, inodes, bytes, needInodes uint64

		want error
	}{
		{"quota-exact", protectedQuotaBytes - 1, 1, 100, 2, 100, 2, nil},
		{"quota-plus-one", protectedQuotaBytes - 1, 2, 100, 2, 100, 2, history.ErrLimit},
		{"disk-plus-one", 0, 1, 99, 2, 100, 2, unix.ENOSPC},
		{"inode-plus-one", 0, 1, 100, 1, 100, 2, unix.ENOSPC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkStorageCapacity(tc.used, tc.add, tc.free, tc.inodes, tc.bytes, tc.needInodes); !errors.Is(err, tc.want) {
				t.Fatal(err, tc.want)
			}
		})
	}
}

func TestProtectedUsageSparseAndUnsafe(t *testing.T) {
	dir, root := fixtureRoot(t)
	path := filepath.Join(dir, "orphan")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(protectedQuotaBytes) + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := protectedUsage(context.Background(), root); !errors.Is(err, history.ErrLimit) {
		t.Fatal("sparse orphan not charged", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", path); err != nil {
		t.Fatal(err)
	}
	if _, err := protectedUsage(context.Background(), root); err == nil {
		t.Fatal("unsafe orphan accepted")
	}
}

func TestFreezeQuotaPreservesSelectedState(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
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
	selected, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(d.root.path, "state-tmp-test-quota")
	f, err := os.Create(orphan)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(protectedQuotaBytes)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := localFreeze(ctx, d, live, s.Workspace); !errors.Is(err, history.ErrLimit) {
		t.Fatal("freeze bypassed quota", err)
	}
	got, err := d.ReadRecord()
	if err != nil || string(got) != string(selected) {
		t.Fatal("selected state changed", err)
	}
	if st, err := os.Stat(orphan); err != nil || st.Size() != int64(protectedQuotaBytes) {
		t.Fatal("orphan evidence removed", err)
	}
	if b, err := os.ReadFile(filepath.Join(live.path, "nested/fact")); err != nil || string(b) != "verified bytes" {
		t.Fatal("live data changed", b, err)
	}
}
