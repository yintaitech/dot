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
)

// Exercise both sides of actual Freeze state publication for the first
// package and a replacement. A killed process cannot run normal cleanup.
func TestFreezePublicationCrash(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
		boundary string
	}{{"first-before", false, "file-sync"}, {"first-after", false, "rename"}, {"replacement-before", true, "file-sync"}, {"replacement-after", true, "rename"}} {
		t.Run(tc.name, func(t *testing.T) {
			h, live, d, s := readyRecordTempFixture(t)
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
			t.Logf("FREEZE_PUBLICATION_CRASH %s recovered", tc.name)
		})
	}
}
