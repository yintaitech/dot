//go:build linux

package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// Explicit post-review physical capacity candidate. Foundation never sets
// DOT_REGISTRY_SCALE_PHYSICAL. This is not a remote clone benchmark.
func TestRegistryPhysicalScaleAcceptance(t *testing.T) {
	raw := os.Getenv("DOT_REGISTRY_SCALE_PHYSICAL")
	if raw == "" {
		t.Skip("formal scale acceptance separately authorized")
	}
	n, e := strconv.Atoi(raw)
	if e != nil || n != 1000 && n != 10000 && n != 120000 {
		t.Fatal("must select exactly 1000, 10000 or 120000")
	}
	ctx := context.Background()
	h, _, _, _ := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	var before, after unix.Statfs_t
	if e = unix.Fstatfs(parent.fd, &before); e != nil {
		t.Fatal(e)
	}
	if before.Ffree < uint64(n)*12 || before.Bavail < uint64(n)*65536/uint64(before.Bsize) {
		t.Fatal("disposable filesystem capacity preflight failed")
	}
	repo, _ := history.ParseUUID(testUUID(1))
	type sample struct{ path, strand, pin string }
	samples := make([]sample, 0, n)
	memberTimes := make([]time.Duration, 0, n)
	start := time.Now()
	for i := 1; i <= n; i++ {
		q := CheckoutSelection{Root: filepath.Join(parentPath, fmt.Sprintf("customer-%06d", i)), Repository: uuidText(repo), Strand: fmt.Sprintf("00000000-0000-4000-8000-%012x", i)}
		pin := fmt.Sprintf("00000000-0000-4000-9000-%012x", i)
		strand, _ := history.ParseUUID(q.Strand)
		revision, _ := history.ParseUUID(pin)
		digest, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, revision, 0, map[string]history.Entry{})
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Mkdir(q.Root, 0700); e != nil {
			t.Fatal(e)
		}
		started := time.Now()
		result, e := initExisting(ctx, h, q, func(_ context.Context, _ sshtransport.Profile, _ string, req wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
			if !req.Initialize || req.RepositoryID != q.Repository || req.StrandID != q.Strand {
				t.Fatal("wrong synthetic binding")
			}
			return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: revision, Sequence: 0, Entries: map[string]history.Entry{}, Digest: digest}, Contents: map[binding.Digest][]byte{}}, nil
		})
		if e != nil || result.Revision != pin || result.Sequence != 0 || result.Strand != q.Strand {
			t.Fatalf("member %d: %+v %v", i, result, e)
		}
		memberTimes = append(memberTimes, time.Since(started))
		samples = append(samples, sample{q.Root, q.Strand, pin})
	}
	elapsed := time.Since(start)
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	if e = verifyV2Associations(ctx, v); e != nil {
		t.Fatal(e)
	}
	var occupied int
	if e = v.db.QueryRow(ctx, "SELECT occupied FROM registry_meta WHERE singleton=1").Scan(&occupied); e != nil || occupied != n {
		t.Fatal(occupied, e)
	}
	lookupTimes := make([]time.Duration, 0, len(samples))
	for i, s := range samples {
		started := time.Now()
		r, found, e := v.lookup(ctx, s.path, false)
		lookupTimes = append(lookupTimes, time.Since(started))
		if e != nil || !found || r.Scope.Strand != s.strand || r.Slot == nil {
			t.Fatal(i, r, found, e)
		}
		// Exact accepted bytes/reference sample separate from directory mapping.
		if i%max(1, n/100) == 0 {
			o, e := v2ObserveMember(ctx, v, s.path)
			if e != nil || o.Revision != s.pin || o.Sequence != "0" || o.Dirty || o.Phase != "READY" {
				t.Fatal(i, o, e)
			}
		}
	}
	if e = unix.Fstatfs(parent.fd, &after); e != nil {
		t.Fatal(e)
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	percentile := func(a []time.Duration, p int) time.Duration {
		sort.Slice(a, func(i, j int) bool { return a[i] < a[j] })
		return a[(len(a)-1)*p/100]
	}
	db, e := os.Stat(filepath.Join(h.RegistryPath, registryDatabaseName))
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("REGISTRY_PHYSICAL_SCALE n=%d elapsed=%s register_p50=%s register_p95=%s lookup_p50=%s lookup_p95=%s lookup_p99=%s db_bytes=%d inodes=%d allocated_blocks=%d heap=%d", n, elapsed, percentile(memberTimes, 50), percentile(memberTimes, 95), percentile(lookupTimes, 50), percentile(lookupTimes, 95), percentile(lookupTimes, 99), db.Size(), before.Ffree-after.Ffree, before.Bavail-after.Bavail, mem.HeapAlloc)
}
