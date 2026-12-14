//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func registryFixture(t *testing.T) (*Root, *RecordDir) {
	t.Helper()
	path, root := fixtureRoot(t)
	raw, err := encodeRegistry(registryState{Version: 1, Entries: []registration{}})
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := encodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lock", "state"} {
		var data []byte
		if name == "state" {
			data = envelope
		}
		if err := os.WriteFile(filepath.Join(path, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(path, "workspaces"), 0700); err != nil {
		t.Fatal(err)
	}
	d, err := LockRecords(path, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return root, d
}

func TestRegistryRegistration(t *testing.T) {
	root, d := registryFixture(t)
	_, live := fixtureRoot(t)
	authority := "v1:" + testUUID(11) + ":" + testUUID(12) + ":" + strings.Repeat("a", 64)
	register := func(live *Root) (string, error) {
		return registerExistingEmpty(d, live, testUUID(1), testUUID(2), testUUID(3), authority, "fixture")
	}
	id, err := register(live)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := loadRegistry(d)
	if err != nil || len(s.Entries) != 1 || s.Entries[0].Workspace != id || s.Entries[0].Slot == nil {
		t.Fatal(s, err)
	}
	slots, err := registrySlots(d, s)
	if err != nil {
		t.Fatal(err)
	}
	slot, err := openChild(slots, id)
	slots.Close()
	if err != nil {
		t.Fatal(err)
	}
	w, err := LockRecords(slot.path, slot.id, false)
	slot.Close()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := w.ReadRecord()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	initial, err := decodeState(raw)
	if err != nil || initial.Phase != "INITIALIZING" || initial.Base != nil || initial.Workspace != id {
		t.Fatal(initial, err)
	}
	if _, err = registeredScan(context.Background(), d, live); err == nil {
		t.Fatal("incomplete checkout exposed as READY")
	}
	if _, err = register(live); err == nil {
		t.Fatal("duplicate registration")
	}
	path, nonempty := fixtureRoot(t)
	if err := os.WriteFile(filepath.Join(path, "existing"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = register(nonempty); err == nil {
		t.Fatal("adopted nonempty root")
	}
	if err := os.Mkdir(filepath.Join(root.path, "workspaces", testUUID(99)), 0700); err != nil {
		t.Fatal(err)
	}
	_, another := fixtureRoot(t)
	if _, err = register(another); err == nil {
		t.Fatal("orphan registration silently ignored")
	}
}

func TestRegistryOverlapAndReservation(t *testing.T) {
	_, d := registryFixture(t)
	_, live := fixtureRoot(t)
	e := registration{Workspace: testUUID(1), RootPath: live.path, Root: rootRecord(live.id)}
	s := registryState{Version: 1, Entries: []registration{e}}
	raw, err := encodeRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceRecord(raw); err != nil {
		t.Fatal(err)
	}
	if slots, err := registrySlots(d, s); err == nil {
		slots.Close()
		t.Fatal("incomplete reservation adopted")
	}
	child := registration{Workspace: testUUID(2), RootPath: live.path + "/nested", Root: diskRoot{"1", "2", "3"}}
	s.Entries = append(s.Entries, child)
	if _, err := encodeRegistry(s); err == nil {
		t.Fatal("nested workspace accepted")
	}
}
