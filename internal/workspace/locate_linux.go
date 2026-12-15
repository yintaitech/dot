//go:build linux

package workspace

import (
	"context"
	"path/filepath"
)

// LocateRegisteredWorkspace consults only the trusted registry. The
// returned labels are never used to re-resolve identity. This lookup
// is not permission to mutate; the coordinator revalidates under lock.
func LocateRegisteredWorkspace(regPath string, regID RootIdentity, path string, implicit bool) (CheckoutSelection, string, bool, error) {
	return locateRegisteredWorkspace(regPath, regID, path, implicit, nil)
}

// LocateReadScope captures the original binding under the same shared
// registry/slot locks as the scope. A changed profile must not rebind it.
func LocateReadScope(regPath string, regID RootIdentity, path string, implicit bool) (CheckoutSelection, string, string, bool, error) {
	var original string
	q, profile, found, err := locateRegisteredWorkspace(regPath, regID, path, implicit, &original)
	return q, profile, original, found, err
}

func locateRegisteredWorkspace(regPath string, regID RootIdentity, path string, implicit bool, original *string) (CheckoutSelection, string, bool, error) {
	var zero CheckoutSelection
	if !validAbsolute(path) {
		return zero, "", false, ErrUnsafe
	}
	ctx := context.Background()
	d, err := openRegistryV2(ctx, regPath, regID)
	if err != nil {
		return zero, "", false, err
	}
	defer d.Close()
	match, found, err := d.lookup(ctx, path, implicit)
	if err != nil || !found {
		return zero, "", false, err
	}
	id, err := ObserveRoot(match.RootPath)
	if err != nil || rootRecord(id) != match.Root {
		return zero, "", false, ErrUnsafe
	}
	if path != match.RootPath {
		actual, err := ObserveRoot(path)
		if err != nil || actual.Device != id.Device || actual.Mount != id.Mount {
			return zero, "", false, ErrUnsafe
		}
		if _, err := filepath.Rel(match.RootPath, path); err != nil {
			return zero, "", false, err
		}
	}
	var state stateRecord
	if match.Slot == nil {
		if match.Initial == nil {
			return zero, "", false, ErrUnsafe
		}
		state = *match.Initial
	} else {
		slot, err := openChild(d.root, "workspaces/"+match.Workspace)
		if err != nil {
			return zero, "", false, err
		}
		defer slot.Close()
		if rootRecord(slot.id) != *match.Slot {
			return zero, "", false, ErrUnsafe
		}
		w, err := LockRecords(slot.path, slot.id, false)
		if err != nil {
			return zero, "", false, err
		}
		defer w.Close()
		raw, err := w.ReadRecord()
		if err != nil {
			return zero, "", false, err
		}
		state, err = decodeState(raw)
		if err != nil {
			return zero, "", false, err
		}
	}
	if state.Root != match.Root || state.RootPath != match.RootPath || state.Workspace != match.Workspace || scopeV2(state) != match.Scope {
		return zero, "", false, ErrUnsafe
	}
	if original != nil {
		if match.Slot == nil {
			return zero, "", false, ErrUnsafe
		}
		*original = state.Authority
	}
	return CheckoutSelection{Root: state.RootPath, Repository: state.Repository, Strand: state.Strand}, state.Profile, true, nil
}
