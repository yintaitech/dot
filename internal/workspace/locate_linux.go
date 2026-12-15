//go:build linux

package workspace

import (
	"path/filepath"
	"strings"
)

// LocateRegisteredWorkspace consults only the trusted registry. The
// returned labels are never used to re-resolve identity. This lookup
// is not permission to mutate; the coordinator revalidates under lock.
func LocateRegisteredWorkspace(regPath string, regID RootIdentity, path string, implicit bool) (CheckoutSelection, string, bool, error) {
	var zero CheckoutSelection
	if !validAbsolute(path) {
		return zero, "", false, ErrUnsafe
	}
	d, err := LockRecords(regPath, regID, false)
	if err != nil {
		return zero, "", false, err
	}
	defer d.Close()
	s, _, err := loadRegistry(d)
	if err != nil {
		return zero, "", false, err
	}
	var match *registration
	for i := range s.Entries {
		e := &s.Entries[i]
		if path != e.RootPath && (!implicit || !strings.HasPrefix(path, e.RootPath+"/")) {
			continue
		}
		if match != nil {
			return zero, "", false, ErrUnsafe
		}
		match = e
	}
	if match == nil {
		return zero, "", false, nil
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
	if state.Root != match.Root || state.RootPath != match.RootPath || state.Workspace != match.Workspace {
		return zero, "", false, ErrUnsafe
	}
	return CheckoutSelection{Root: state.RootPath, Repository: state.Repository, Strand: state.Strand}, state.Profile, true, nil
}
