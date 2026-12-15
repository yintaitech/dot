//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUnpublishedFreezeRetiresWithoutAdoption(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "first"
		if existing {
			name = "replacement"
		}
		t.Run(name, func(t *testing.T) {
			h, live, d, s := readyRecordTempFixture(t)
			ctx := context.Background()
			path := filepath.Join(live.path, "nested/fact")
			var active string
			if existing {
				if err := os.WriteFile(path, []byte("active"), 0600); err != nil {
					t.Fatal(err)
				}
				v, err := localFreeze(ctx, d, live, s.Workspace)
				if err != nil {
					t.Fatal(err)
				}
				active = v.Package.Request
			}
			s, err := loadSelectedState(d)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("abandoned"), 0600); err != nil {
				t.Fatal(err)
			}
			d.replaceStep = func(name string, action func() error) error {
				if name == "rename" {
					return unix.EIO
				}
				return action()
			}
			if v, err := localFreeze(ctx, d, live, s.Workspace); v != nil || !errors.Is(err, unix.EIO) {
				t.Fatal("unexpected publication", v, err)
			}
			d.Close()
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			selected, err := loadSelectedState(d)
			if err != nil || !sameJSON(selected, s) {
				t.Fatal("unpublished package selected", selected, err)
			}
			names, err := os.ReadDir(filepath.Join(d.root.path, "packages"))
			if err != nil {
				t.Fatal(err)
			}
			var orphan string
			for _, n := range names {
				if n.Name() != active {
					if orphan != "" {
						t.Fatal("multiple orphans")
					}
					orphan = n.Name()
				}
			}
			if orphan == "" {
				t.Fatal("no abandoned package")
			}
			// Fail after publishing the retirement reference but before
			// parent fsync; the restart must recover exact cleanup, not
			// adopt the orphan or invalidate the previous active package.
			base, err := readBase(ctx, d, selected)
			if err != nil {
				t.Fatal(err)
			}
			d.replaceStep = func(name string, action func() error) error {
				if name == "dir-sync" {
					return unix.EIO
				}
				return action()
			}
			if err := retireUnpublishedFreeze(ctx, d, selected, base); !errors.Is(err, unix.EIO) {
				t.Fatal("retirement publication not interrupted", err)
			}
			d.Close()
			d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			selected, err = loadSelectedState(d)
			if err != nil || selected.RetiredPackage == nil || selected.RetiredPackage.ID != orphan ||
				!sameJSON(selected.Package, s.Package) || !sameJSON(selected.Carry, s.Carry) {
				t.Fatal("retirement association changed", selected, err)
			}
			if err := os.WriteFile(path, []byte("fresh"), 0600); err != nil {
				t.Fatal(err)
			}
			v, err := localFreeze(ctx, d, live, s.Workspace)
			if err != nil || v.Package.Request == orphan || v.Package.Request == active {
				t.Fatal("fresh freeze did not allocate a new key", v, err)
			}
			b, err := os.ReadFile(filepath.Join(v.CandidatePath, "nested/fact"))
			if err != nil || string(b) != "fresh" {
				t.Fatal("old bytes reused", b, err)
			}
			names, err = os.ReadDir(filepath.Join(d.root.path, "packages"))
			if err != nil || len(names) != 1 || names[0].Name() != v.Package.Request {
				t.Fatal("cleanup incomplete", names, err)
			}
		})
	}
}

func TestUnpublishedFreezeCorruptRemainsBlocked(t *testing.T) {
	_, live, d, s := readyRecordTempFixture(t)
	ctx := context.Background()
	parent := filepath.Join(d.root.path, "packages")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(parent, testUUID(99))
	if err := os.Mkdir(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := localFreeze(ctx, d, live, s.Workspace); err == nil {
		t.Fatal("incomplete package accepted")
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatal("orphan evidence removed", err)
	}
	got, err := loadSelectedState(d)
	if err != nil || !sameJSON(got, s) {
		t.Fatal("selected state changed", got, err)
	}
}
