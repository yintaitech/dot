//go:build linux

package workspace

import (
	"errors"
	"path/filepath"
	"sort"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

// rootCreation is a protected reservation made before the new live root
// exists. The root is first created in the trusted registry, its identity
// durably recorded, then moved into the reserved parent without replacement.
type rootCreation struct {
	Workspace  string    `json:"workspace_uuid"`
	Path       string    `json:"root_path"`
	Parent     diskRoot  `json:"parent"`
	Staged     *diskRoot `json:"staged_root"`
	Repository string    `json:"repository"`
	Strand     string    `json:"strand"`
	Revision   string    `json:"revision"`
	Principal  string    `json:"principal"`
	Authority  string    `json:"authority_binding"`
	Profile    string    `json:"profile_hint"`
}

func (r rootCreation) valid() bool {
	return validUUID(r.Workspace) && validAbsolute(r.Path) && r.Parent.valid() &&
		(r.Staged == nil || r.Staged.valid()) && validUUID(r.Repository) && validUUID(r.Strand) &&
		(r.Revision == "" || validUUID(r.Revision)) && validUUID(r.Principal) &&
		validBinding(r.Authority) && r.Profile != "" && len(r.Profile) <= 1024 &&
		history.ValidatePath(filepath.Base(r.Path)) == nil
}

func rootIfExists(parent *Root, name string) (*Root, error) {
	r, err := openChild(parent, name)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	return r, err
}

// openCheckoutRoot runs under the registry lock. Existing roots are merely
// observed here; registration and exact association checks still follow.
// Creation requires a trusted parent from host configuration and an
// otherwise complete registry. Missing registered roots never get recreated.
func openCheckoutRoot(d *RecordDir, h CheckoutHost, q CheckoutSelection, authority string) (*Root, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain {
		return nil, ErrUnsafe
	}
	s, raw, err := loadRegistry(d)
	if err != nil {
		return nil, err
	}
	if s.Creating == nil {
		id, err := ObserveRoot(q.Root)
		if err == nil {
			return OpenRoot(q.Root, id)
		}
		if !errors.Is(err, unix.ENOENT) {
			return nil, err
		}
	}
	if !validAbsolute(h.WorkspaceParent) || filepath.Dir(q.Root) != h.WorkspaceParent ||
		!disjoint(d.root.path, h.WorkspaceParent) || !disjoint(h.StageDir, h.WorkspaceParent) {
		return nil, ErrUnsafe
	}
	parentID, err := ObserveRoot(h.WorkspaceParent)
	if err != nil || parentID != h.WorkspaceParentID || parentID.Device != d.root.id.Device || parentID.Mount != d.root.id.Mount {
		return nil, ErrUnsafe
	}
	parent, err := OpenRoot(h.WorkspaceParent, parentID)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	// All previously registered workspaces must be intact. The only
	// allowed unfinished creation is the selected reservation.
	check := s
	check.Creating = nil
	slots, err := registrySlots(d, check)
	if err != nil {
		return nil, err
	}
	slots.Close()
	name := filepath.Base(q.Root)
	for _, e := range s.Entries {
		if !disjoint(e.RootPath, q.Root) {
			return nil, ErrUnsafe
		}
	}
	if s.Creating == nil {
		id, err := history.AllocateUUID()
		if err != nil {
			return nil, err
		}
		r := &rootCreation{
			Workspace: uuidText(id), Path: q.Root, Parent: rootRecord(parent.id),
			Repository: q.Repository, Strand: q.Strand, Revision: q.Revision,
			Principal: h.Profile.PrincipalID, Authority: authority, Profile: h.ProfileName,
		}
		if !r.valid() {
			return nil, ErrUnsafe
		}
		// A live root appearing after the original absence check is not
		// an invitation to adopt it.
		live, err := rootIfExists(parent, name)
		if err != nil {
			return nil, err
		}
		if live != nil {
			live.Close()
			return nil, ErrUnsafe
		}
		s.Creating = r
		if err := registryCapacity(s, maxRecord); err != nil {
			return nil, err
		}
		next, err := encodeRegistry(s)
		if err != nil {
			return nil, err
		}
		if err := d.syncSelectedRecord(raw); err != nil {
			return nil, err
		}
		if err := d.ReplaceRecord(next); err != nil {
			return nil, err
		}
		raw = next
	}
	r := s.Creating
	if r.Path != q.Root || r.Parent != rootRecord(parent.id) || r.Repository != q.Repository ||
		r.Strand != q.Strand || r.Revision != q.Revision || r.Principal != h.Profile.PrincipalID ||
		r.Authority != authority || r.Profile != h.ProfileName {
		return nil, ErrUnsafe
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return nil, err
	}
	temp := "root-" + r.Workspace
	staged, err := rootIfExists(d.root, temp)
	if err != nil {
		return nil, err
	}
	if staged != nil {
		defer staged.Close()
	}
	live, err := rootIfExists(parent, name)
	if err != nil {
		return nil, err
	}
	if live != nil {
		defer live.Close()
	}
	if staged != nil && live != nil {
		return nil, ErrUnsafe
	}
	if r.Staged == nil {
		if live != nil {
			return nil, ErrUnsafe
		}
		if staged == nil {
			staged, err = mkdirGeneration(d.root, temp)
			if err != nil {
				return nil, err
			}
			defer staged.Close()
		}
		if _, err := staged.List(".", 0); err != nil {
			return nil, err
		}
		if err := syncDir(staged); err != nil {
			return nil, err
		}
		if err := syncDir(d.root); err != nil {
			return nil, err
		}
		id := rootRecord(staged.id)
		r.Staged = &id
		next, err := encodeRegistry(s)
		if err != nil {
			return nil, err
		}
		if err := d.ReplaceRecord(next); err != nil {
			return nil, err
		}
	}
	if staged != nil {
		if rootRecord(staged.id) != *r.Staged {
			return nil, ErrUnsafe
		}
		if _, err := staged.List(".", 0); err != nil {
			return nil, err
		}
		if err := parent.Check(); err != nil {
			return nil, err
		}
		if err := d.root.Check(); err != nil {
			return nil, err
		}
		if err := unix.Renameat2(d.root.fd, temp, parent.fd, name, unix.RENAME_NOREPLACE); err != nil {
			return nil, err
		}
		live, err = openChild(parent, name)
		if err != nil {
			return nil, err
		}
		defer live.Close()
	}
	if live == nil || rootRecord(live.id) != *r.Staged {
		return nil, ErrUnsafe
	}
	if _, err := live.List(".", 0); err != nil {
		return nil, err
	}
	for _, dir := range []*Root{live, parent, d.root} {
		if err := syncDir(dir); err != nil {
			return nil, err
		}
	}
	// Atomically convert the root reservation to the existing slot
	// registration protocol. The same allocated workspace ID is retained.
	initial := stateRecord{
		Version: 1, Workspace: r.Workspace, RootPath: r.Path, Root: rootRecord(live.id),
		Repository: r.Repository, Strand: r.Strand, Principal: r.Principal, Authority: r.Authority,
		Profile: r.Profile, Phase: "INITIALIZING", Carry: []string{},
	}
	s.Creating = nil
	s.Entries = append(s.Entries, registration{Workspace: initial.Workspace, RootPath: initial.RootPath, Root: initial.Root, Initial: &initial})
	sort.Slice(s.Entries, func(i, j int) bool { return s.Entries[i].RootPath < s.Entries[j].RootPath })
	next, err := encodeRegistry(s)
	if err != nil {
		return nil, err
	}
	if err := d.ReplaceRecord(next); err != nil {
		return nil, err
	}
	if _, err := finishRegistration(d, live, initial); err != nil {
		return nil, err
	}
	return OpenRoot(live.path, live.id)
}
