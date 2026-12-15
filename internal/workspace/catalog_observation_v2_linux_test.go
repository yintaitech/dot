//go:build linux

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type observationCrashFixture struct {
	Host CheckoutHost
	Path string
	Cut  int
}

func sourceV2(h CheckoutHost, n int) wire.CatalogResult {
	r := wire.CatalogResult{Query: wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: testUUID(1)}, Repository: &wire.CatalogRepository{RepositoryID: testUUID(1), Name: "customers", Role: "admin"}, Strands: []wire.CatalogStrand{}, Grants: []wire.CatalogGrant{}}
	for i := 0; i < n; i++ {
		r.Strands = append(r.Strands, wire.CatalogStrand{RepositoryID: testUUID(1), RepositoryName: "customers", StrandID: fmt.Sprintf("00000000-0000-4000-8000-%012x", 30+i), Name: "customer", RevisionID: fmt.Sprintf("00000000-0000-4000-9000-%012x", 60+i), Sequence: "1", Role: "admin"})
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
		if cut != 0 {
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
			if e = v.db.Verify(ctx); e != nil {
				t.Fatal(e)
			}
		})
	}
}
