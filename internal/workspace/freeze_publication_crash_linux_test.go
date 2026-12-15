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

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

// Materialize an independently bound historical ignore rule through the
// same checkout coordinator. The untracked leaf is never in the baseline.
func readyFreezeIgnoreFixture(t *testing.T) (CheckoutHost, *Root, *RecordDir, stateRecord) {
	t.Helper()
	h, q, live, snapshot := checkoutHostFixture(t)
	repo, _ := history.ParseUUID(q.Repository)
	strand, _ := history.ParseUUID(q.Strand)
	asset, _ := history.ParseUUID(testUUID(31))
	version, _ := history.ParseUUID(testUUID(32))
	rule := []byte("scratch/\n")
	digest := binding.Hash(rule)
	snapshot.Manifest.Entries[".dotignore"] = history.Entry{Asset: asset, Version: version, Content: history.Content{Length: uint64(len(rule)), Digest: digest}}
	snapshot.Contents[digest] = rule
	checked, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, snapshot.Manifest.Revision, snapshot.Manifest.Sequence, snapshot.Manifest.Entries)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Manifest.Digest = checked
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
	if err := os.Mkdir(filepath.Join(live.path, "scratch"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(live.path, "scratch/customer.csv"), []byte("retained ignored bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	return h, live, d, s
}

// Exercise both sides of actual Freeze state publication for the first
// package and a replacement. A killed process cannot run normal cleanup.
func TestFreezePublicationCrash(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
		boundary string
		ignore   bool
	}{{"first-before", false, "file-sync", false}, {"first-after", false, "rename", false}, {"replacement-before", true, "file-sync", false}, {"replacement-after", true, "rename", false},
		{"ignore-first-before", false, "file-sync", true}, {"ignore-first-after", false, "rename", true}, {"ignore-replacement-before", true, "file-sync", true}, {"ignore-replacement-after", true, "rename", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := readyRecordTempFixture
			if tc.ignore {
				fixture = readyFreezeIgnoreFixture
			}
			h, live, d, s := fixture(t)
			ctx := context.Background()
			path := filepath.Join(live.path, "nested/fact")
			var old string
			if tc.existing {
				if err := os.WriteFile(path, []byte("old candidate"), 0600); err != nil {
					t.Fatal(err)
				}
				v, err := localFreeze(ctx, d, live, s.Workspace)
				if err != nil {
					t.Fatal(err)
				}
				old = v.Package.Request
			}
			before, err := loadSelectedState(d)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("new candidate"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.ignore {
				if err := os.WriteFile(filepath.Join(live.path, ".dotignore"), []byte("other/\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			d.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestCommitPublicationCrashChild$")
			cmd.Env = append(os.Environ(),
				"DOT_TEST_COMMIT_CRASH_REGISTRY="+h.RegistryPath,
				"DOT_TEST_COMMIT_CRASH_LIVE="+live.path,
				"DOT_TEST_COMMIT_CRASH_PHASE=freeze",
				"DOT_TEST_COMMIT_CRASH_BOUNDARY="+tc.boundary,
			)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("expected killed child: %v: %s", err, out)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("unexpected child status: %v: %s", exit, out)
			}
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			got, err := loadSelectedState(d)
			if err != nil {
				t.Fatal(err)
			}
			if got.Phase != "READY" || got.Pending != nil || !sameJSON(got.Base, before.Base) {
				t.Fatal("unexpected publication state", got)
			}
			parent := filepath.Join(d.root.path, "packages")
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			var abandoned string
			for _, entry := range entries {
				if entry.Name() != old {
					if abandoned != "" {
						t.Fatal("multiple unexpected packages")
					}
					abandoned = entry.Name()
				}
			}
			if abandoned == "" {
				t.Fatal("missing new durable package")
			}
			if tc.boundary == "file-sync" {
				if !sameJSON(got, before) {
					t.Fatal("unselected Freeze changed state", got)
				}
			} else {
				if got.Package == nil || got.Package.ID != abandoned || !sameJSON(got.RetiredPackage, before.Package) {
					t.Fatal("selected Freeze association changed", got)
				}
			}
			if got.Package != nil {
				base, err := readBase(ctx, d, got)
				if err != nil {
					t.Fatal(err)
				}
				v, err := readFrozen(ctx, d, got, base, true)
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(v.CandidatePath, "nested/fact"))
				want := "new candidate"
				if tc.boundary == "file-sync" {
					want = "old candidate"
				}
				if err != nil || string(b) != want {
					t.Fatal("selected package bytes changed", string(b), err)
				}
				if tc.ignore && tc.boundary == "rename" && (!sameJSON(got.Carry, []string{"scratch/customer.csv"}) || !sameJSON(v.Package.Expansion, []string{"scratch/customer.csv"})) {
					t.Fatal("published expansion warning lost", got.Carry, v.Package.Expansion)
				}
			}
			// User edits remain live, and an explicit new Freeze must not
			// reuse either the old key or the interrupted package's key.
			if b, err := os.ReadFile(path); err != nil || string(b) != "new candidate" {
				t.Fatal("live bytes changed", string(b), err)
			}
			if err := os.WriteFile(path, []byte("fresh"), 0600); err != nil {
				t.Fatal(err)
			}
			v, err := localFreeze(ctx, d, live, before.Workspace)
			if err != nil {
				t.Fatal(err)
			}
			if v.Package.Request == old || v.Package.Request == abandoned {
				t.Fatal("reused interrupted request key")
			}
			fresh, err := os.ReadFile(filepath.Join(v.CandidatePath, "nested/fact"))
			if err != nil || string(fresh) != "fresh" {
				t.Fatal("wrong fresh bytes", string(fresh), err)
			}
			entries, err = os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != v.Package.Request {
				t.Fatal("cleanup incomplete", entries, err)
			}
			if tc.ignore {
				want := []string{"scratch/customer.csv"}
				state, err := loadSelectedState(d)
				if err != nil || !sameJSON(state.Carry, want) || !sameJSON(v.Package.Expansion, want) {
					t.Fatal("expansion not preserved", state.Carry, v.Package.Expansion, err)
				}
				rule := filepath.Join(live.path, ".dotignore")
				if err := os.WriteFile(rule, []byte("scratch/\n"), 0600); err != nil {
					t.Fatal(err)
				}
				hidden, err := localFreeze(ctx, d, live, before.Workspace)
				if err != nil || len(hidden.Package.Expansion) != 0 {
					t.Fatal("re-ignore did not exclude leaf", err)
				}
				if _, err := os.Stat(filepath.Join(hidden.CandidatePath, "scratch/customer.csv")); !os.IsNotExist(err) {
					t.Fatal("ignored bytes entered candidate", err)
				}
				state, err = loadSelectedState(d)
				if err != nil || !sameJSON(state.Carry, want) {
					t.Fatal("re-ignore lost carry", state.Carry, err)
				}
				if err := os.WriteFile(rule, []byte("other/\n"), 0600); err != nil {
					t.Fatal(err)
				}
				exposed, err := localFreeze(ctx, d, live, before.Workspace)
				if err != nil || !sameJSON(exposed.Package.Expansion, want) {
					t.Fatal("warning lost on re-exposure", err)
				}
				for _, p := range []string{live.path, exposed.CandidatePath} {
					b, err := os.ReadFile(filepath.Join(p, "scratch/customer.csv"))
					if err != nil || string(b) != "retained ignored bytes" {
						t.Fatal("ignored bytes changed", err)
					}
				}
				t.Logf("IGNORE_CARRY_CRASH %s recovered", tc.name)
			}
			t.Logf("FREEZE_PUBLICATION_CRASH %s recovered", tc.name)
		})
	}
}
