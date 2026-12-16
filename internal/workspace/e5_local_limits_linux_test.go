//go:build linux

package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// This tests the current scan and Update projection on an actual 100k-entry
// single Strand. It does not publish an Update, perform SSH transfer, or waive
// independent durable-intent and filesystem allocation budgets.
func TestE5LocalPhysicalScanAndUpdateProjection(t *testing.T) {
	if os.Getenv("DOT_E5_PHYSICAL_LIMITS") != "1" {
		t.Skip("separately scheduled disposable single-Strand ext4 boundary only")
	}
	dir, live := fixtureRoot(t)
	var fs unix.Statfs_t
	if err := unix.Fstatfs(live.fd, &fs); err != nil || fs.Type != unix.EXT4_SUPER_MAGIC {
		t.Fatal("explicit ext4 fixture required", err, fs.Type)
	}
	// Nearly 100k empty directories consume real inodes and filesystem
	// blocks. Check capacity before creating any, and only in fixtureRoot.
	if uint64(fs.Ffree) < 110_000 || fs.Bsize <= 0 || uint64(fs.Bavail)*uint64(fs.Bsize) < 768*1024*1024 {
		t.Fatal("insufficient disposable inode or block budget")
	}
	const physical = 100_000
	if history.MaxEntries != physical {
		t.Fatal("L09 contract mismatch", history.MaxEntries)
	}
	ctx := context.Background()
	rule := "*.tmp\n"
	sentinel := []byte{0, 9, 255, 10}
	writeUpdateFixture(t, live, ".dotignore", rule)
	writeUpdateFixture(t, live, "tracked", "base")
	writeUpdateFixture(t, live, "private.tmp", string(sentinel))
	// Three root files + 99,996 empty untracked directories = 99,999.
	for i := 0; i < physical-4; i++ {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("d%05d", i)), 0700); err != nil {
			t.Fatal(i, err)
		}
	}
	base := map[string]store.File{
		".dotignore": updateFile(71, rule),
		"tracked":    updateFile(72, "base"),
	}
	target := map[string]store.File{
		".dotignore": base[".dotignore"], "tracked": base["tracked"],
		"ordinary": updateFile(73, "next"),
	}
	current, err := live.Scan(ctx, base, nil, nil)
	if err != nil || current.Entries != physical-1 || len(current.Changes) != 0 {
		t.Fatal("pre-update clean physical baseline", err)
	}
	plan, err := planUpdate(ctx, live, base, target, nil, nil)
	if err != nil || plan.Entries != physical || len(plan.Inventory) != physical-1 ||
		len(plan.Actions) != 1 || plan.Actions[0].Path != "ordinary" || plan.Actions[0].Kind != "INSTALL" {
		t.Fatal("exact projection rejected or failed to retain local topology", err)
	}
	// Ensure the exact local ignored file and every empty untracked directory
	// are actually present in the planner's inventory, not inferred from count.
	dirs, keep := 0, false
	for _, n := range plan.Inventory {
		if n.Kind == unix.S_IFDIR {
			dirs++
		}
		if n.Path == "private.tmp" && n.Kind == unix.S_IFREG {
			keep = true
		}
	}
	if dirs != physical-4 || !keep {
		t.Fatal("lost ignored or untracked inventory", dirs, keep)
	}
	// Keeping the same observed tree, this target is individually legal but
	// would add a second path, projecting ONE over the physical bound.
	target["other"] = updateFile(74, "excess")
	if p, err := planUpdate(ctx, live, base, target, nil, nil); !errors.Is(err, history.ErrLimit) || p != nil {
		t.Fatal("projected plus-one did not reject", err)
	}
	unchanged, err := live.Scan(ctx, base, nil, nil)
	if err != nil || !reflect.DeepEqual(unchanged, current) {
		t.Fatal("failed projection changed base scan", err)
	}
	for _, p := range []string{"ordinary", "other"} {
		if _, err := os.Lstat(filepath.Join(dir, p)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("projection wrote target", p, err)
		}
	}
	if private, err := os.ReadFile(filepath.Join(dir, "private.tmp")); err != nil || !bytes.Equal(private, sentinel) {
		t.Fatal("ignored bytes not preserved", err)
	}
	// Independently exercise the real current scan's exact/+1 pair. Add
	// only fixture-created untracked paths, all ignored under unchanged rules.
	writeUpdateFixture(t, live, "exact.tmp", "exact")
	atLimit, err := live.Scan(ctx, base, nil, nil)
	if err != nil || atLimit.Entries != physical || len(atLimit.Changes) != 0 {
		t.Fatal("exact physical scan failed", err)
	}
	writeUpdateFixture(t, live, "excess.tmp", "over")
	if r, err := live.Scan(ctx, base, nil, nil); !errors.Is(err, history.ErrLimit) || r != nil {
		t.Fatal("physical plus-one did not reject", err)
	}
	if extra, err := os.ReadFile(filepath.Join(dir, "excess.tmp")); err != nil || string(extra) != "over" {
		t.Fatal("rejected scan mutated extra path", err)
	}
	t.Log("E5D_L09_SCAN_PROJECTION complete physical_exact=100000 physical_excess=100001 projected_exact=100000 projected_excess=100001 ignored_bytes_preserved=true no_update_publication_claim=true")
}

func TestE5ExpansionCarryAndWarningCardinality(t *testing.T) {
	const limit = 10_000
	if history.MaxLiveAssets != limit {
		t.Fatal("L10 contract mismatch", history.MaxLiveAssets)
	}
	// E legitimately retains previously exposed files across quiesced base
	// transitions, including re-ignored entries. Add two new warnings under
	// the old policy while preserving the independent 1,000-change ceiling.
	carry := make([]string, limit-2)
	for i := range carry {
		carry[i] = fmt.Sprintf("prior-%05d.tmp", i)
	}
	before := append([]string(nil), carry...)
	base := map[string]store.File{".dotignore": updateFile(81, "*.tmp\n")}
	changes := []ScanChange{{"fresh-a.tmp", 1}, {"fresh-b.tmp", 1}, {"prior-00000.tmp", 1}}
	w, e, err := computeExpansion(base, changes, carry)
	want := append([]string{"fresh-a.tmp", "fresh-b.tmp"}, before...)
	if err != nil || !reflect.DeepEqual(e, want) || !reflect.DeepEqual(w, []string{"fresh-a.tmp", "fresh-b.tmp", "prior-00000.tmp"}) {
		t.Fatal("exact carry/warning set mismatch", len(e), w, err)
	}
	changes = append(changes, ScanChange{"zz-new.tmp", 1})
	if w, e, err := computeExpansion(base, changes, carry); !errors.Is(err, history.ErrLimit) || w != nil || e != nil || !reflect.DeepEqual(carry, before) {
		t.Fatal("carry excess did not fail closed without truncating existing input", len(e), w, err)
	}
	t.Log("E5D_L10_CARRY exact=10000 excess=10001 exact_warning_union=true no_truncation=true serialization_not_exercised=true")
}

// Compare the allocation-aware walker with a distinct filepath-based oracle
// after actual verified Base, freeze and Pending publication. This is a small
// reachable-state accounting test, not simulated ENOSPC or a 2GiB write.
func TestE5ProtectedChargeReachableBaseFreezePending(t *testing.T) {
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
	state, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	charge := func() uint64 {
		t.Helper()
		var expected uint64
		err := filepath.WalkDir(d.root.path, func(p string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			var st unix.Stat_t
			if err := unix.Lstat(p, &st); err != nil {
				return err
			}
			if !entry.IsDir() && !entry.Type().IsRegular() {
				return fmt.Errorf("unexpected fixture entry type %s", p)
			}
			expected += max(uint64(st.Size), uint64(st.Blocks)*512)
			return nil
		})
		got, prodErr := protectedUsage(ctx, d.root)
		if err != nil || prodErr != nil || got == 0 || got != expected {
			t.Fatal("protected charge mismatch", got, expected, prodErr, err)
		}
		return got
	}
	base := charge()
	reviewed := []byte("logical candidate bytes")
	writeUpdateFixture(t, live, "nested/fact", string(reviewed))
	if actual := charge(); actual != base {
		t.Fatal("live edit was charged to protected state", actual, base)
	}
	view, err := localFreeze(ctx, d, live, state.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	frozen := charge()
	if frozen <= base {
		t.Fatal("reachable frozen generation did not increase charge")
	}
	session := sessionAssociation{Authority: state.Authority, Principal: state.Principal}
	metadata := binding.Metadata([]byte("small bounded fixture"), nil)
	expect := binding.InputDigest(binding.Hash(view.Descriptor), metadata)
	p, err := prepareGuardedPending(ctx, d, live, session, metadata, expect)
	if err != nil {
		t.Fatal(err)
	}
	pending := charge()
	if pending <= frozen {
		t.Fatal("reachable Pending did not increase charge")
	}
	writeUpdateFixture(t, live, "nested/fact", "later live, not charged or substituted")
	if charge() != pending {
		t.Fatal("late live edit was charged to protected state")
	}
	selected, err := loadSelectedState(d)
	if err != nil || selected.Phase != "PENDING" {
		t.Fatal("pending was not retained", err)
	}
	reopened, err := loadPending(ctx, d, selected, true)
	if err != nil || !sameJSON(reopened.Record, p.Record) {
		t.Fatal("pending identity changed", err)
	}
	files, err := pendingCandidate(ctx, d, *reopened)
	if err != nil || !bytes.Equal(files["nested/fact"].Bytes, reviewed) {
		t.Fatal("reviewed pending bytes changed", err)
	}
	t.Logf("E5D_L18_REACHABLE_ACCOUNTING base=%d frozen=%d pending=%d live_excluded=true original_pending_preserved=true exact_quota_not_exercised=true", base, frozen, pending)
}
