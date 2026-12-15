//go:build linux

package workspace

import (
	"bytes"
	"errors"

	"golang.org/x/sys/unix"
)

// finishRegistration resumes ONLY the exact durable reservation and
// accepts existing protected entries only when their identity/content
// matches that reservation. All other slots must be fully registered.
// A damaged partial file or an unexpected artifact is retained and blocks.
func finishRegistration(d *RecordDir, live *Root, initial stateRecord) (string, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || !initial.valid() ||
		initial.Phase != "INITIALIZING" || initial.RootPath != live.path ||
		initial.Root != rootRecord(live.id) || !disjoint(d.root.path, live.path) ||
		d.root.id.Device != live.id.Device || d.root.id.Mount != live.id.Mount {
		return "", ErrUnsafe
	}
	s, raw, err := loadRegistry(d)
	if err != nil {
		return "", err
	}
	payload, err := encodeState(initial)
	if err != nil {
		return "", err
	}
	envelope, err := encodeRecord(payload)
	if err != nil {
		return "", err
	}
	idx := -1
	for i, e := range s.Entries {
		if e.Workspace != initial.Workspace {
			if e.Slot == nil {
				return "", ErrUnsafe
			}
			continue
		}
		if e.Slot != nil || e.Initial == nil {
			return "", ErrUnsafe
		}
		expected, err := encodeState(*e.Initial)
		if err != nil || !bytes.Equal(expected, payload) {
			return "", ErrUnsafe
		}
		idx = i
	}
	if idx < 0 {
		return "", ErrUnsafe
	}
	if err := checkRegistrationRoot(live, initial); err != nil {
		return "", err
	}
	slots, err := openChild(d.root, "workspaces")
	if err != nil {
		return "", err
	}
	defer slots.Close()
	names, err := slots.List(".", len(s.Entries))
	if err != nil {
		return "", err
	}
	byID := map[string]registration{}
	for _, e := range s.Entries {
		if !disjoint(d.root.path, e.RootPath) {
			return "", ErrUnsafe
		}
		byID[e.Workspace] = e
	}
	seen := map[string]bool{}
	for _, name := range names {
		e, ok := byID[name]
		if !ok {
			return "", ErrUnsafe
		}
		seen[name] = true
		if e.Slot != nil {
			slot, err := openChild(slots, name)
			if err != nil {
				return "", err
			}
			id := rootRecord(slot.id)
			slot.Close()
			if id != *e.Slot {
				return "", ErrUnsafe
			}
		}
	}
	for _, e := range s.Entries {
		if e.Slot != nil && !seen[e.Workspace] {
			return "", ErrUnsafe
		}
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return "", err
	}
	name := initial.Workspace
	if !seen[name] {
		if err := unix.Mkdirat(slots.fd, name, 0700); err != nil {
			return "", err
		}
	}
	slot, err := openChild(slots, name)
	if err != nil {
		return "", err
	}
	defer slot.Close()
	children, err := slot.List(".", 3)
	if err != nil {
		return "", err
	}
	existing := map[string]bool{}
	for _, child := range children {
		switch child {
		case "lock", "state", "generations":
			existing[child] = true
		default:
			return "", ErrUnsafe
		}
	}
	// Slot creation precedes these writes in order. Refuse an impossible
	// partial order rather than recreating missing authority state.
	if existing["state"] && !existing["lock"] || existing["generations"] && !existing["state"] {
		return "", ErrUnsafe
	}
	if existing["lock"] {
		if err := syncFileBytes(slot, "lock", nil); err != nil {
			return "", err
		}
	} else if err := createProtectedFile(slot, "lock", nil); err != nil {
		return "", err
	}
	if existing["state"] {
		if err := syncFileBytes(slot, "state", envelope); err != nil {
			return "", err
		}
	} else if err := createProtectedFile(slot, "state", envelope); err != nil {
		return "", err
	}
	if !existing["generations"] {
		if err := unix.Mkdirat(slot.fd, "generations", 0700); err != nil {
			return "", err
		}
	}
	g, err := openChild(slot, "generations")
	if err != nil {
		return "", err
	}
	defer g.Close()
	if _, err := g.List(".", 0); err != nil {
		return "", err
	}
	if err := syncDir(g); err != nil {
		return "", err
	}
	if err := syncDir(slot); err != nil {
		return "", err
	}
	if err := syncDir(slots); err != nil {
		return "", err
	}
	w, err := LockRecords(slot.path, slot.id, true)
	if err != nil {
		return "", err
	}
	defer w.Close()
	if err := w.syncSelectedRecord(payload); err != nil {
		return "", err
	}
	if err := checkRegistrationRoot(live, initial); err != nil {
		return "", err
	}
	if err := syncDir(live); err != nil {
		return "", err
	}
	id := rootRecord(slot.id)
	s.Entries[idx].Slot = &id
	s.Entries[idx].Initial = nil
	complete, err := encodeRegistry(s)
	if err != nil {
		return "", err
	}
	if err := d.ReplaceRecord(complete); err != nil {
		return "", err
	}
	return name, nil
}

// resumeRegistration checks the caller's exact intended association against
// the reserved record, never accepting new scope/profile or principal.
func resumeRegistration(d *RecordDir, live *Root, q CheckoutSelection, principal, authority, profile string) (bool, error) {
	s, _, err := loadRegistry(d)
	if err != nil {
		return false, err
	}
	for _, e := range s.Entries {
		if e.Slot != nil {
			continue
		}
		if e.RootPath != live.path || e.Initial == nil {
			return false, ErrUnsafe
		}
		p := *e.Initial
		if p.InitTarget != nil {
			return false, ErrUnsafe
		}
		if p.Repository != q.Repository || p.Strand != q.Strand || p.Principal != principal ||
			p.Authority != authority || p.Profile != profile {
			return false, ErrUnsafe
		}
		_, err := finishRegistration(d, live, p)
		return err == nil, err
	}
	return false, nil
}

// recoverStagedCheckout reuses a fully durable, exactly associated intent
// if the state replacement was interrupted before MATERIALIZING. Partial
// or ambiguous staged artifacts remain blocked; never choose a new target.
func recoverStagedCheckout(d *RecordDir, live *Root, s stateRecord) (bool, error) {
	if s.Phase != "INITIALIZING" || s.Root != rootRecord(live.id) || s.RootPath != live.path {
		return false, ErrUnsafe
	}
	stage, err := openChild(d.root, "checkout")
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer stage.Close()
	return recoverCheckoutIntent(d, live, s, stage)
}
