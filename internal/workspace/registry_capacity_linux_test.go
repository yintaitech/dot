//go:build linux

package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

func capacityCollection(path, binding string, parent RootIdentity, n int) collectionRecord {
	c := collectionRecord{ID: testUUID(12), Path: path, Parent: rootRecord(parent), Repository: testUUID(1), Name: "customers", Principal: testUUID(3), Authority: binding, Profile: "fixture", Pins: make([]collectionPin, n)}
	for i := range c.Pins {
		c.Pins[i] = collectionPin{Strand: fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1), Name: "customer", Revision: fmt.Sprintf("00000000-0000-4001-8000-%012x", i+1), Sequence: "1"}
	}
	return c
}

func TestRegistryCapacityReservationAndRecovery(t *testing.T) {
	h, _, _, _ := checkoutHostFixture(t)
	old, legacy := registryFixture(t)
	legacy.Close()
	h.RegistryPath, h.RegistryID = old.path, old.id
	_, parent := fixtureRoot(t)
	h.WorkspaceParent = parent.path
	h.WorkspaceParentID = parent.id
	authority, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	c := capacityCollection(filepath.Join(parent.path, "customers"), authority, parent.id, 3)
	reg, e := LockRecords(h.RegistryPath, h.RegistryID, true)
	if e != nil {
		t.Fatal(e)
	}
	defer reg.Close()
	state, raw, e := loadRegistry(reg)
	if e != nil {
		t.Fatal(e)
	}
	state.Collections = []collectionRecord{c}
	// Find the exact conservative capacity for the same production function
	// using a small limit. The raw plan fits well before the fully
	// reserved registrations and transition boundary.
	low, high := 1, maxRecord
	for low < high {
		mid := low + (high-low)/2
		if registryCapacity(state, mid) == nil {
			high = mid
		} else {
			low = mid + 1
		}
	}
	bound := low
	plan, e := encodeRegistry(state)
	if e != nil || len(plan) >= bound {
		t.Fatal(len(plan), bound, e)
	}
	if e = publishCollectionPlan(reg, state, raw, bound-1); !errors.Is(e, history.ErrLimit) {
		t.Fatal(e)
	}
	again, e := reg.ReadRecord()
	if e != nil || !bytes.Equal(raw, again) {
		t.Fatal("capacity rejection changed protected registry", e)
	}
	// At exact admitted limit, prove parent creation and child Creating ->
	// INITIALIZING -> final slot are all covered by the reserve.
	if e = publishCollectionPlan(reg, state, raw, bound); e != nil {
		t.Fatal(e)
	}
	state, raw, e = loadRegistry(reg)
	if e != nil {
		t.Fatal(e)
	}
	root, e := createCollectionRoot(reg, state, raw, 0, h)
	if e != nil {
		t.Fatal(e)
	}
	state, raw, e = loadRegistry(reg)
	if e != nil {
		t.Fatal(e)
	}
	c = state.Collections[0]
	p := c.Pins[0]
	r := rootCreation{Workspace: testUUID(90), Path: filepath.Join(c.Path, p.Strand), Parent: rootRecord(root), Repository: c.Repository, Strand: p.Strand, Revision: p.Revision, Principal: c.Principal, Authority: c.Authority, Profile: c.Profile}
	state.Creating = &r
	if e = registryCapacity(state, bound); e != nil {
		t.Fatal("previously admitted Creating rejected", e)
	}
	next, e := encodeRegistry(state)
	if e != nil {
		t.Fatal(e)
	}
	if e = reg.ReplaceRecord(next); e != nil {
		t.Fatal(e)
	}
	// Recover actual durable reservation rather than forge a terminal row.
	childHost := h
	childHost.WorkspaceParent = c.Path
	childHost.WorkspaceParentID = root
	child, e := openCheckoutRoot(reg, childHost, CheckoutSelection{Root: r.Path, Repository: r.Repository, Strand: r.Strand, Revision: r.Revision}, authority)
	if e != nil {
		t.Fatal(e)
	}
	defer child.Close()
	state, _, e = loadRegistry(reg)
	if e != nil || state.Creating != nil || len(state.Entries) != 1 || state.Entries[0].Slot == nil {
		t.Fatal(state, e)
	}
	if e = registryCapacity(state, bound); e != nil {
		t.Fatal("remaining reservation no longer fits", e)
	}
	// An unrelated ordinary workspace cannot take capacity reserved for
	// the other two children. Project new Creating before publishing it.
	extra := rootCreation{Workspace: testUUID(91), Path: filepath.Join(parent.path, strings.Repeat("x", 200)), Parent: rootRecord(parent.id), Repository: c.Repository, Strand: testUUID(92), Principal: c.Principal, Authority: c.Authority, Profile: c.Profile}
	state.Creating = &extra
	if e = registryCapacity(state, bound); !errors.Is(e, history.ErrLimit) {
		t.Fatal("reserved capacity stolen", e)
	}
}

func TestRegistryRejectsReal32MiBCollectionLimit(t *testing.T) {
	authority := "v1:" + testUUID(11) + ":" + testUUID(12) + ":" + fmt.Sprintf("%064x", 1)
	c := capacityCollection("/fixture/customers", authority, RootIdentity{Device: 1, Inode: 2, Mount: 3}, 100000)
	state := registryState{Version: 1, Entries: []registration{}, Collections: []collectionRecord{c}}
	plan, e := json.Marshal(state)
	if e != nil || len(plan) >= maxRecord {
		t.Fatal("raw plan should fit", len(plan), e)
	}
	if e = registryCapacity(state, maxRecord); !errors.Is(e, history.ErrLimit) {
		t.Fatal("oversize final plan accepted", len(plan), e)
	}
}
