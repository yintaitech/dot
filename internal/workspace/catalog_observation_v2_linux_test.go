//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type observationCrashFixture struct {
	Host CheckoutHost
	Path string
	Cut  int
}

func sourceV2(h CheckoutHost, n int) wire.CatalogResult {
	r := wire.CatalogResult{Query: wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: testUUID(1)}, Repository: &wire.CatalogRepository{RepositoryID: testUUID(1), Name: "fixture/customers", Role: "admin"}, Strands: []wire.CatalogStrand{}, Grants: []wire.CatalogGrant{}}
	for i := 0; i < n; i++ {
		r.Strands = append(r.Strands, wire.CatalogStrand{RepositoryID: testUUID(1), RepositoryName: "fixture/customers", StrandID: fmt.Sprintf("00000000-0000-4000-8000-%012x", 30+i), Name: fmt.Sprintf("customer-%d", i), RevisionID: fmt.Sprintf("00000000-0000-4000-9000-%012x", 60+i), Sequence: "1", Role: "admin"})
	}
	return r
}
func observationScopeForTest(t *testing.T, h CheckoutHost, path string, c v2Collection) v2ObservationScope {
	t.Helper()
	active, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	s := v2ObservationScope{Path: path, Parent: rootRecord(h.WorkspaceParentID), Repo: testUUID(1), Authority: active, Original: active, Principal: h.Profile.PrincipalID, Profile: h.ProfileName}
	if c.Plan != nil {
		s.Plan, e = v2AttemptText(c.Plan)
		if e != nil {
			t.Fatal(e)
		}
	}
	if c.Observed != nil {
		s.Observed, e = v2AttemptText(c.Observed)
		if e != nil {
			t.Fatal(e)
		}
	}
	return s
}
func advanceObservationFixture(t *testing.T, v *registryV2, h CheckoutHost, path string, n, cut int) {
	t.Helper()
	ctx := context.Background()
	c, e := v.readCollectionPins(ctx, path)
	if e != nil {
		if !errors.Is(e, sql.ErrNoRows) || cut != 0 && cut != 2 {
			t.Fatal(e)
		}
	}
	s := observationScopeForTest(t, h, path, c)
	o, e := beginV2Observation(ctx, v, s)
	if e != nil {
		t.Fatal(e)
	}
	kill := func(step int) {
		if cut == step {
			if e = unix.Kill(os.Getpid(), unix.SIGKILL); e != nil {
				t.Fatal(e)
			}
			t.Fatal("not killed")
		}
	}
	kill(1)
	raw := sourceV2(h, n)
	if e = sealV2Observation(v, o, s, raw); e != nil {
		t.Fatal(e)
	}
	kill(2)
	r, digest, e := loadV2Observation(ctx, v, o)
	if e != nil {
		t.Fatal(e)
	}
	kill(3)
	c, e = prepareCollectionV2(ctx, v, o, s, r)
	if e != nil {
		t.Fatal(e)
	}
	if cut == 6 {
		v.step = func(name string) {
			if name == "catalog-chunk" {
				kill(6)
			}
		}
	}
	if e = stageCollectionV2(ctx, v, o, c, catalogPins(r), digest); e != nil {
		t.Fatal(e)
	}
	kill(4)
	if _, e = publishCollectionV2(ctx, v, o, c, false, registrydb.MaxClaims); e != nil {
		t.Fatal(e)
	}
	kill(5)
}
func TestCatalogObservationCrashChild(t *testing.T) {
	raw := os.Getenv("DOT_TEST_V2_OBSERVATION_CRASH")
	if raw == "" {
		return
	}
	var f observationCrashFixture
	if e := json.Unmarshal([]byte(raw), &f); e != nil {
		t.Fatal(e)
	}
	v, e := openRegistryV2(context.Background(), f.Host.RegistryPath, f.Host.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	n := 2
	if f.Cut == 6 {
		n = 1001
	}
	advanceObservationFixture(t, v, f.Host, f.Path, n, f.Cut)
	t.Fatal("fault boundary not reached")
}
func TestCatalogObservationPublicationCrash(t *testing.T) {
	for _, cut := range []int{1, 2, 3, 4, 5, 6} {
		t.Run(strconv.Itoa(cut), func(t *testing.T) {
			ctx := context.Background()
			h, _, _, _ := checkoutHostFixture(t)
			parentPath, parent := fixtureRoot(t)
			h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
			path := filepath.Join(parentPath, "customers")
			v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
			if e != nil {
				t.Fatal(e)
			}
			advanceObservationFixture(t, v, h, path, 1, 0)
			v.Close()
			raw, e := json.Marshal(observationCrashFixture{h, path, cut})
			if e != nil {
				t.Fatal(e)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestCatalogObservationCrashChild$")
			cmd.Env = append(os.Environ(), "DOT_TEST_V2_OBSERVATION_CRASH="+string(raw))
			output, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) {
				t.Fatalf("expected SIGKILL: %v %s", e, output)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatal(e, string(output))
			}
			calls := 0
			fetch := func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error) {
				calls++
				return sourceV2(h, 1), nil
			}
			materialize := func(context.Context, CheckoutHost, CheckoutSelection) (CheckoutResult, error) {
				return CheckoutResult{}, ErrUnsafe
			}
			result, e := syncCollection(ctx, h, path, "", "", false, fetch, materialize)
			if e == nil || result.State == "READY" {
				t.Fatal("regressed READY", result, e)
			}
			v, e = openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
			if e != nil {
				t.Fatal(e)
			}
			defer v.Close()
			got, e := v.readCollectionPins(ctx, path)
			if e != nil {
				t.Fatal(e)
			}
			if cut == 1 {
				if calls != 0 || len(got.Record.latestPins()) != 1 {
					t.Fatal("ambiguous source replaced", calls, got)
				}
				if _, e = v.db.Observation(ctx, path); e != nil {
					t.Fatal("lost pending marker", e)
				}
			} else {
				want := 2
				if cut == 6 {
					want = 1001
				}
				if len(got.Record.latestPins()) != want {
					t.Fatal("lost verified watermark", got)
				}
				if cut != 5 && calls != 0 || cut == 5 && calls != 1 {
					t.Fatal("wrong source recovery", calls)
				}
			}
			var retired int
			if e = v.db.QueryRow(ctx, "SELECT count(*) FROM catalog_retirement WHERE path=?", path).Scan(&retired); e != nil || retired != 0 {
				t.Fatal("orphan retirement not drained", retired, e)
			}
			obs, e := openChild(v.root, "observations")
			if e != nil {
				t.Fatal(e)
			}
			names, e := obs.List(".", 1)
			obs.Close()
			if e != nil {
				t.Fatal(e)
			}
			if cut == 1 {
				if len(names) != 0 {
					t.Fatal("unexpected source", names)
				}
			} else if len(names) != 0 {
				t.Fatal("published spool retained", names)
			}
			if e = v.db.Verify(ctx); e != nil {
				t.Fatal(e)
			}
		})
	}
}

// A sealed first-clone observation has no collection record yet. Both
// selector directions must compare the new request with the resolved repo.
func TestCatalogRecoveryCrossSelector(t *testing.T) {
	for _, byName := range []bool{true, false} {
		t.Run(fmt.Sprint(byName), func(t *testing.T) {
			ctx := context.Background()
			h, _, _, _ := checkoutHostFixture(t)
			parentPath, parent := fixtureRoot(t)
			h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
			path := filepath.Join(parentPath, "customers")
			v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
			if e != nil {
				t.Fatal(e)
			}
			scope := observationScopeForTest(t, h, path, v2Collection{})
			source := sourceV2(h, 0)
			wrongRepo, wrongName := testUUID(99), ""
			rightRepo, rightName := testUUID(1), ""
			if byName {
				scope.Repo = ""
				scope.Name = "fixture/customers"
				source.Query.RepositoryID = ""
				source.Query.Name = "fixture/customers"
			} else {
				wrongRepo, wrongName = "", "fixture/different"
				rightRepo, rightName = "", "fixture/customers"
			}
			o, e := beginV2Observation(ctx, v, scope)
			if e != nil {
				t.Fatal(e)
			}
			if e = sealV2Observation(v, o, scope, source); e != nil {
				t.Fatal(e)
			}
			v.Close()
			fetch := func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error) {
				t.Fatal("sealed source must not refetch")
				return wire.CatalogResult{}, nil
			}
			materialize := func(context.Context, CheckoutHost, CheckoutSelection) (CheckoutResult, error) {
				t.Fatal("empty collection has no members")
				return CheckoutResult{}, nil
			}
			if _, e = syncCollection(ctx, h, path, wrongRepo, wrongName, true, fetch, materialize); e == nil {
				t.Fatal("wrong cross-selector accepted")
			}
			if _, e = os.Stat(path); !os.IsNotExist(e) {
				t.Fatal("wrong repo materialized", e)
			}
			v, e = openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
			if e != nil {
				t.Fatal(e)
			}
			marker, e := v.db.Observation(ctx, path)
			if e != nil || string(marker.Attempt) != string(o.Attempt) {
				t.Fatal("original marker lost", e)
			}
			v.Close()
			result, e := syncCollection(ctx, h, path, rightRepo, rightName, true, fetch, materialize)
			if e != nil || result.State != "READY" || result.Repository != testUUID(1) {
				t.Fatal(result, e)
			}
		})
	}
}

func TestCatalogRetirementPartialUnlinkAndWrongInode(t *testing.T) {
	ctx := context.Background()
	h, _, _, _ := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	path := filepath.Join(parentPath, "customers")
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	advanceObservationFixture(t, v, h, path, 1, 0)
	var attempt []byte
	if e = v.db.QueryRow(ctx, "SELECT attempt FROM catalog_retirement WHERE path=?", path).Scan(&attempt); e != nil {
		t.Fatal(e)
	}
	name, e := v2AttemptText(attempt)
	if e != nil {
		t.Fatal(e)
	}
	base := filepath.Join(v.root.path, "observations", name)
	if e = os.Rename(base, base+"-original"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(base, 0700); e != nil {
		t.Fatal(e)
	}
	if e = retirePendingV2Observations(ctx, v, path); e == nil {
		t.Fatal("wrong inode reclaimed")
	}
	if e = os.Remove(base); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(base+"-original", base); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(base, "catalog")); e != nil {
		t.Fatal(e)
	}
	if e = retirePendingV2Observations(ctx, v, path); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(base); !os.IsNotExist(e) {
		t.Fatal("partial deletion not resumed", e)
	}
	var count int
	if e = v.db.QueryRow(ctx, "SELECT count(*) FROM catalog_retirement WHERE path=?", path).Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
}

// First clone crashes after the source is sealed, before there is a
// collection DB record. Only a verified fenced successor can recover it;
// original authority must live on in both collection and actual members.
func TestFirstCloneSealedObservationSuccession(t *testing.T) {
	ctx := context.Background()
	h, _, _, _ := checkoutHostFixture(t)
	parentPath, parent := fixtureRoot(t)
	h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
	path := filepath.Join(parentPath, "customers")
	original, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(observationCrashFixture{h, path, 2})
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCatalogObservationCrashChild$")
	cmd.Env = append(os.Environ(), "DOT_TEST_V2_OBSERVATION_CRASH="+string(raw))
	output, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) {
		t.Fatalf("expected SIGKILL: %v %s", e, output)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal(e, string(output))
	}
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	marker, e := v.db.Observation(ctx, path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.readCollectionPins(ctx, path); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("premature collection", e)
	}
	v.Close()
	key, e := base64.StdEncoding.DecodeString(h.Profile.HostKey)
	if e != nil {
		t.Fatal(e)
	}
	key[len(key)-1] ^= 1
	h.Profile.HostKey = base64.StdEncoding.EncodeToString(key)
	h.Profile.ActivationID = "77777777-7777-4777-8777-777777777777"
	active, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	fetch := func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error) {
		t.Fatal("sealed source must never refetch")
		return wire.CatalogResult{}, nil
	}
	calls := 0
	materialize := func(ctx context.Context, host CheckoutHost, q CheckoutSelection) (CheckoutResult, error) {
		calls++
		return checkoutSelected(ctx, host, q, func(_ context.Context, p sshtransport.Profile, origin string, r wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
			if origin != original || !p.AllowsOriginal(origin) || r.RevisionID != q.Revision {
				t.Fatal("lost original or repinned", origin, r)
			}
			repo, _ := history.ParseUUID(q.Repository)
			strand, _ := history.ParseUUID(q.Strand)
			rev, _ := history.ParseUUID(q.Revision)
			entries := map[string]history.Entry{}
			digest, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, 1, entries)
			if e != nil {
				return wire.SnapshotData{}, e
			}
			return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: rev, Sequence: 1, Entries: entries, Digest: digest}, Contents: map[binding.Digest][]byte{}}, nil
		}, -1, true, false)
	}
	// No proof, incomplete proof, and unrelated lineage must all fail
	// without touching the original marker or any workspace.
	if _, e = syncCollection(ctx, h, path, testUUID(1), "", true, fetch, materialize); e == nil || calls != 0 {
		t.Fatal("unapproved successor accepted", e, calls)
	}
	edge := wire.SuccessionEdge{Predecessor: original, Successor: active, Host: h.Profile.Host, Port: strconv.Itoa(int(h.Profile.Port)), User: h.Profile.User, Evidence: "isolated test", Approved: true, Verified: true, Fenced: false}
	h.Profile.Succession = &wire.Succession{Authority: h.Profile.AuthorityID, Records: []wire.SuccessionEdge{edge}}
	if _, e = syncCollection(ctx, h, path, testUUID(1), "", true, fetch, materialize); e == nil || calls != 0 {
		t.Fatal("unfenced successor accepted", e, calls)
	}
	h.Profile.Succession.Records[0].Fenced = true
	bad := h
	bad.Profile.AuthorityID = testUUID(99)
	if _, e = syncCollection(ctx, bad, path, testUUID(1), "", true, fetch, materialize); e == nil || calls != 0 {
		t.Fatal("different authority lineage accepted", e, calls)
	}
	v, e = openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	kept, e := v.db.Observation(ctx, path)
	if e != nil || string(kept.Attempt) != string(marker.Attempt) {
		t.Fatal("marker lost", e)
	}
	v.Close()
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("illegal attempt created root", e)
	}
	result, e := syncCollection(ctx, h, path, testUUID(1), "", true, fetch, materialize)
	if e != nil || result.State != "READY" || calls != 2 {
		t.Fatal(result, e, calls)
	}
	v, e = openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	c, e := v.readCollectionPins(ctx, path)
	if e != nil || c.Record.Authority != original || len(c.Record.Pins) != 2 {
		t.Fatal("wrong collection origin", c, e)
	}
	for _, pin := range c.Record.Pins {
		r, found, e := v.lookup(ctx, filepath.Join(path, pin.Strand), false)
		if e != nil || !found || r.Scope.Authority != original {
			t.Fatal("wrong registered member origin", r, e)
		}
	}
}
