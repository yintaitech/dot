//go:build linux

package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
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
	// The shared host can free unrelated blocks/inodes during this test.
	// Attribute allocation only to our isolated registry and workspace tree.
	// Preserve signed global deltas separately as diagnostic context.
	var ownInodes, ownBytes uint64
	seen := map[[2]uint64]bool{}
	for _, path := range []string{h.RegistryPath, parentPath} {
		if e = filepath.WalkDir(path, func(p string, _ fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			var st unix.Stat_t
			if e = unix.Lstat(p, &st); e != nil {
				return e
			}
			key := [2]uint64{uint64(st.Dev), st.Ino}
			if !seen[key] {
				seen[key] = true
				ownInodes++
				ownBytes += uint64(st.Blocks) * 512
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	t.Logf("REGISTRY_PHYSICAL_SCALE n=%d elapsed=%s register_p50=%s register_p95=%s lookup_p50=%s lookup_p95=%s lookup_p99=%s db_bytes=%d own_inodes=%d own_allocated_bytes=%d global_inode_delta=%d global_block_delta=%d heap=%d", n, elapsed, percentile(memberTimes, 50), percentile(memberTimes, 95), percentile(lookupTimes, 50), percentile(lookupTimes, 95), percentile(lookupTimes, 99), db.Size(), ownInodes, ownBytes, int64(before.Ffree)-int64(after.Ffree), int64(before.Bavail)-int64(after.Bavail), mem.HeapAlloc)
}

// Measure actual collection publication writer contention. This is a
// separately gated metadata calibration, not a physical clone benchmark.
// Foundation never sets DOT_REGISTRY_COLLECTION_PUBLICATION.
func TestRegistryCollectionPublicationCalibration(t *testing.T) {
	raw := os.Getenv("DOT_REGISTRY_COLLECTION_PUBLICATION")
	if raw == "" {
		t.Skip("collection publication calibration separately authorized")
	}
	n, e := strconv.Atoi(raw)
	if e != nil || n != 1000 && n != 10000 && n != 100000 {
		t.Fatal("select exactly 1000, 10000 or 100000 members")
	}
	ctx := context.Background()
	h, q, _, _ := checkoutHostFixture(t)
	q.Revision = ""
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	path := filepath.Join(parentPath, "calibration-collection")
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	scope := observationScopeForTest(t, h, path, v2Collection{})
	o, e := beginV2Observation(ctx, v, scope)
	if e != nil {
		t.Fatal(e)
	}
	if e = sealV2Observation(v, o, scope, sourceV2(h, n)); e != nil {
		t.Fatal(e)
	}
	catalog, digest, e := loadV2Observation(ctx, v, o)
	if e != nil {
		t.Fatal(e)
	}
	c, e := prepareCollectionV2(ctx, v, o, scope, catalog)
	if e != nil {
		t.Fatal(e)
	}
	if e = stageCollectionV2(ctx, v, o, c, catalogPins(catalog), digest); e != nil {
		t.Fatal(e)
	}
	mode := os.Getenv("DOT_REGISTRY_COLLECTION_PUBLICATION_REFRESH")
	if mode != "" && mode != "1" && mode != "registered" {
		t.Fatal("invalid refresh mode")
	}
	refresh := mode != ""
	var oldMembers []collectionPin
	if refresh {
		c, e = publishCollectionV2(ctx, v, o, c, false, registrydb.MaxClaims)
		if e != nil {
			t.Fatal(e)
		}
		if e = retireV2Observation(ctx, v, o); e != nil {
			t.Fatal(e)
		}
		if mode == "registered" {
			src := sourceV2(h, n)
			fakeFetch := func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error) {
				return src, nil
			}
			fakeCheckout := func(ctx context.Context, child CheckoutHost, sel CheckoutSelection) (CheckoutResult, error) {
				return checkoutInitial(ctx, child, sel, func(_ context.Context, _ sshtransport.Profile, _ string, req wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
					repo, _ := history.ParseUUID(req.RepositoryID)
					strand, _ := history.ParseUUID(req.StrandID)
					rev, _ := history.ParseUUID(req.RevisionID)
					entries := map[string]history.Entry{}
					md, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, 1, entries)
					return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: rev, Sequence: 1, Entries: entries, Digest: md}, Contents: map[binding.Digest][]byte{}}, e
				}, -1)
			}
			start := time.Now()
			result, e := syncCollectionV2(ctx, h, path, "", "", false, fakeFetch, fakeCheckout)
			if e != nil || result.State != "READY" || result.Updated != n {
				t.Fatal("registered setup", e)
			}
			t.Logf("REGISTRY_REGISTERED_REFRESH_SETUP n=%d elapsed=%s", n, time.Since(start))
			c, e = v.readCollectionPins(ctx, path)
			if e != nil {
				t.Fatal(e)
			}
			oldMembers = append([]collectionPin{}, c.Record.Pins...)
		}
		scope = observationScopeForTest(t, h, path, c)
		o, e = beginV2Observation(ctx, v, scope)
		if e != nil {
			t.Fatal(e)
		}
		next := sourceV2(h, n)
		for i := range next.Strands {
			next.Strands[i].Sequence = "2"
			next.Strands[i].RevisionID = fmt.Sprintf("00000000-0000-4000-a000-%012x", 60+i)
		}
		if e = sealV2Observation(v, o, scope, next); e != nil {
			t.Fatal(e)
		}
		catalog, digest, e = loadV2Observation(ctx, v, o)
		if e != nil {
			t.Fatal(e)
		}
		c, e = prepareCollectionV2(ctx, v, o, scope, catalog)
		if e != nil {
			t.Fatal(e)
		}
		if e = stageCollectionV2(ctx, v, o, c, catalogPins(catalog), digest); e != nil {
			t.Fatal(e)
		}
	}
	// Independent physical registration with synthetic verified empty Genesis.
	// The contender opens its own SQLite connection after the publication
	// writer acquires BEGIN IMMEDIATE; the hook adds no intentional hold time.
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	rev, _ := history.ParseUUID(testUUID(55))
	entries := map[string]history.Entry{}
	md, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, 0, entries)
	if e != nil {
		t.Fatal(e)
	}
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: rev, Sequence: 0, Entries: entries, Digest: md}, Contents: map[binding.Digest][]byte{}}, nil
	}
	acquired := make(chan struct{})
	ready := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var writerStart, writerCommitStart, writerCommitReturn time.Time
	writerCtx := registrydb.WithWriteTrace(ctx, func(step string) {
		switch step {
		case "acquired":
			writerStart = time.Now()
			close(acquired)
		case "commit-start":
			writerCommitStart = time.Now()
		case "commit-return":
			writerCommitReturn = time.Now()
		}
	})
	type outcome struct {
		start, attempt, acquired, beginReturn, end time.Time
		err                                        error
	}
	contender := make(chan outcome, 1)
	go func() {
		var once sync.Once
		var attempt, lockAcquired, beginReturn time.Time
		start := time.Now()
		contenderCtx := registrydb.WithWriteTrace(ctx, func(step string) {
			switch step {
			case "attempt":
				once.Do(func() {
					close(ready)
					select {
					case <-acquired:
					case <-release:
					}
					attempt = time.Now()
				})
			case "acquired":
				if beginReturn.IsZero() {
					lockAcquired = time.Now()
					beginReturn = lockAcquired
				}
			case "begin-failed":
				if beginReturn.IsZero() {
					beginReturn = time.Now()
				}
			}
		})
		_, e := initExisting(contenderCtx, h, q, fetch)
		contender <- outcome{start, attempt, lockAcquired, beginReturn, time.Now(), e}
	}()
	select {
	case <-ready:
	case result := <-contender:
		t.Fatal("contender failed before BEGIN IMMEDIATE", result.err)
	case <-time.After(30 * time.Second):
		t.Fatal("contender did not reach writer boundary")
	}
	start := time.Now()
	published, publishErr := publishCollectionV2(writerCtx, v, o, c, refresh, registrydb.MaxClaims)
	finished := time.Now()
	if publishErr != nil {
		t.Fatal("publication", publishErr)
	}
	result := <-contender
	if writerStart.IsZero() {
		t.Fatal("missing writer acquisition sample")
	}
	if result.start.IsZero() {
		t.Fatal(result.err)
	}
	overlap := !result.attempt.IsZero() && !result.attempt.Before(writerStart) && result.attempt.Before(writerCommitStart) && !result.beginReturn.IsZero() && (result.acquired.IsZero() || !result.beginReturn.Before(writerCommitStart))
	if writerCommitStart.IsZero() || writerCommitReturn.IsZero() {
		t.Fatal("missing writer commit timing")
	}
	t.Logf("REGISTRY_COLLECTION_PUBLICATION members=%d publish_elapsed=%s writer_hold_lower=%s writer_hold_upper=%s independent_registration_elapsed=%s overlap=%t write_attempt_delay=%s contender_begin_wait=%s contender_acquired=%t mode=%s independent_error=%v", n, finished.Sub(start), writerCommitStart.Sub(writerStart), writerCommitReturn.Sub(writerStart), result.end.Sub(result.start), overlap, result.attempt.Sub(writerStart), result.beginReturn.Sub(result.attempt), !result.acquired.IsZero(), mode, result.err)
	if !overlap {
		t.Fatal("contender did not overlap the publication; calibration invalid")
	}
	if result.err != nil {
		// A bounded SQLITE_BUSY is the specific risk being measured, not a
		// successful first registration. Preserve the observation and measure
		// exact retry after writer release; any other failure is a real failure.
		var code interface{ Code() int }
		if !errors.As(result.err, &code) || code.Code()&255 != 5 {
			t.Fatal("independent registration", result.err)
		}
		retry := time.Now()
		r, e := initExisting(ctx, h, q, fetch)
		t.Logf("REGISTRY_COLLECTION_PUBLICATION_BUSY_RETRY elapsed=%s result=%v", time.Since(retry), e)
		if e != nil || r.Revision != uuidText(rev) {
			t.Fatal("independent registration failed retry", r, e)
		}
	}
	var count int
	if e = v.db.QueryRow(ctx, "SELECT occupied FROM registry_meta WHERE singleton=1").Scan(&count); e != nil || count != n+1 {
		t.Fatal("quota or registration lost", count, e)
	}
	actual := assertPublishedSelection(t, ctx, v, path, o.Attempt, published, n)
	expected := catalogPins(catalog)
	expectedDigest, e := pinsDigestV2(expected)
	if e != nil || !bytes.Equal(expectedDigest, digest) {
		t.Fatal("independent source digest", e)
	}
	seen := map[string]bool{}
	for i, p := range expected {
		if actual.Record.Pins[i] != p {
			t.Fatal("pin mismatch", i)
		}
		claim, e := v.db.Claim(ctx, filepath.Join(path, p.Strand))
		wantPhase := "RESERVED"
		if mode == "registered" {
			wantPhase = "REGISTERED"
		}
		if e != nil || claim.Phase != wantPhase || len(claim.Collection) != 16 || len(claim.Workspace) != 16 || claim.Path != filepath.Join(path, p.Strand) || seen[string(claim.Workspace)] {
			t.Fatal("claim mismatch", i, e)
		}
		seen[string(claim.Workspace)] = true
		if mode == "registered" {
			r, e := decodeV2Registration(claim)
			if e != nil || r.Scope.Repository != actual.Record.Repository || r.Scope.Strand != p.Strand || r.Scope.Authority != actual.Record.Authority || r.Scope.Principal != actual.Record.Principal || r.Scope.Profile != actual.Record.Profile {
				t.Fatal("registered claim scope", i, e)
			}
			local, e := v2ObserveMember(ctx, v, claim.Path)
			if e != nil || local.Workspace != r.Workspace || local.Revision != oldMembers[i].Revision || local.Sequence != oldMembers[i].Sequence || local.Dirty || local.Phase != "READY" {
				t.Fatal("registered prior state changed", i, e)
			}
		} else {
			var body v2ReservedPin
			if e = decodeStrictJSON(claim.Body, &body); e != nil || body.Pin != p || body.Scope.Repository != actual.Record.Repository || body.Scope.Strand != p.Strand || body.Scope.Authority != actual.Record.Authority || body.Scope.Principal != actual.Record.Principal || body.Scope.Profile != actual.Record.Profile {
				t.Fatal("claim scope or revision mismatch", i, e)
			}
		}
		cid, e := registryUUID(actual.Record.ID)
		if e != nil || !bytes.Equal(cid, claim.Collection) {
			t.Fatal("collection identity", i, e)
		}
	}
	if mode == "registered" {
		if e = verifyV2Associations(ctx, v); e != nil {
			t.Fatal(e)
		}
	}
	if e = v.db.Verify(ctx); e != nil {
		t.Fatal(e)
	}
	if e = retireV2Observation(ctx, v, o); e != nil {
		t.Fatal(e)
	}
}

// Compare persisted generation identities, not the deduplicated materialized
// Record.Observed slice. The same generation is intentionally both pointers.
func assertPublishedSelection(t *testing.T, ctx context.Context, v *registryV2, path string, attempt []byte, published v2Collection, n int) v2Collection {
	t.Helper()
	actual, e := v.readCollectionPins(ctx, path)
	if e != nil || !bytes.Equal(actual.Plan, attempt) || !bytes.Equal(actual.Plan, published.Plan) || !bytes.Equal(actual.Observed, attempt) || !bytes.Equal(actual.Observed, published.Observed) || len(actual.Record.Pins) != n {
		t.Fatal("selected plan/observed", e)
	}
	return actual
}

func TestRegistryPublicationSelectedGeneration(t *testing.T) {
	ctx := context.Background()
	h, _, _, _ := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	path := filepath.Join(parentPath, "small-publication")
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	var prior v2Collection
	for i := 0; i < 2; i++ {
		scope := observationScopeForTest(t, h, path, prior)
		o, e := beginV2Observation(ctx, v, scope)
		if e != nil {
			t.Fatal(e)
		}
		src := sourceV2(h, 2)
		if i == 1 {
			for j := range src.Strands {
				src.Strands[j].RevisionID = fmt.Sprintf("00000000-0000-4000-a000-%012x", 60+j)
				src.Strands[j].Sequence = "2"
			}
		}
		if e = sealV2Observation(v, o, scope, src); e != nil {
			t.Fatal(e)
		}
		catalog, digest, e := loadV2Observation(ctx, v, o)
		if e != nil {
			t.Fatal(e)
		}
		c, e := prepareCollectionV2(ctx, v, o, scope, catalog)
		if e != nil {
			t.Fatal(e)
		}
		if e = stageCollectionV2(ctx, v, o, c, catalogPins(catalog), digest); e != nil {
			t.Fatal(e)
		}
		published, e := publishCollectionV2(ctx, v, o, c, i == 1, registrydb.MaxClaims)
		if e != nil {
			t.Fatal(e)
		}
		prior = assertPublishedSelection(t, ctx, v, path, o.Attempt, published, 2)
		for j, p := range catalogPins(catalog) {
			if prior.Record.Pins[j] != p {
				t.Fatal("selected incorrect pin", p)
			}
		}
		if e = retireV2Observation(ctx, v, o); e != nil {
			t.Fatal(e)
		}
	}
}
