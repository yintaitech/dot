//go:build linux

package workspace

import (
	"encoding/json"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
)

// Registry admission must reserve all final registrations of every protected
// collection, plus the largest single Creating/INITIALIZING transition.
// Otherwise a durable reservation can fit but its completion cannot. All
// growth admissions use the same bound so an ordinary checkout cannot take
// space reserved for a previously admitted incomplete collection.
func registryCapacity(s registryState, limit int) error {
	if limit < 1 || limit > maxRecord {
		return ErrUnsafe
	}
	const maxUint = "18446744073709551615"
	const placeholder = "00000000-0000-4000-8000-000000000001"
	biggest := diskRoot{Device: maxUint, Inode: maxUint, Mount: maxUint}
	projected := s
	projected.Creating = nil
	projected.Entries = append([]registration{}, s.Entries...)
	projected.Collections = append([]collectionRecord(nil), s.Collections...)
	// The staged-to-final root replacement has one identity at most. Reserve
	// the largest encoded identity even while both pointers are still null.
	for i := range projected.Collections {
		c := &projected.Collections[i]
		if c.Root == nil {
			c.Root = &biggest
			c.Staged = nil
		}
		c.Ready = false // false is one byte larger than true
		c.RefreshRequired = true
		c.CatalogBlocked = true // reserve the durable per-collection overflow barrier
	}
	extra := 0
	size := func(v any) (int, error) { b, e := json.Marshal(v); return len(b), e }
	keepExtra := func(n int) {
		if n > extra {
			extra = n
		}
	}
	paths := map[string]bool{}
	active := 0
	for i, e := range projected.Entries {
		paths[e.RootPath] = true
		if e.Slot != nil {
			continue
		}
		active++
		if e.Initial == nil {
			return ErrUnsafe
		}
		before, err := size(e)
		if err != nil {
			return err
		}
		e.Slot = &biggest
		e.Initial = nil
		after, err := size(e)
		if err != nil {
			return err
		}
		keepExtra(before - after)
		projected.Entries[i] = e
	}
	if s.Creating != nil {
		active++
	}
	if active > 1 {
		return ErrUnsafe
	}
	base, err := size(projected)
	if err != nil {
		return err
	}
	if base > limit {
		return history.ErrLimit
	}
	total := base
	count := len(projected.Entries)
	add := func(r rootCreation) error {
		if paths[r.Path] {
			return nil
		}
		paths[r.Path] = true
		count++
		if count > history.MaxEntries {
			return history.ErrLimit
		}
		// Maximal encoded uint64 identities; root_creation always contains
		// the selected path, full binding, principal, profile and optional pin.
		r.Workspace = placeholder
		r.Parent = biggest
		r.Staged = &biggest
		if r.Revision == "" {
			r.Revision = placeholder
		}
		final := registration{Workspace: placeholder, RootPath: r.Path, Root: biggest, Slot: &biggest}
		n, e := size(final)
		if e != nil {
			return e
		}
		if n+1 > limit-total {
			return history.ErrLimit
		}
		total += n + 1 // comma, even first
		creating, e := size(r)
		if e != nil {
			return e
		}
		initial := stateRecord{Version: 1, Workspace: placeholder, RootPath: r.Path, Root: biggest, Repository: r.Repository, Strand: r.Strand, Principal: r.Principal, Authority: r.Authority, Profile: r.Profile, Phase: "INITIALIZING", Carry: []string{}}
		pending := registration{Workspace: placeholder, RootPath: r.Path, Root: biggest, Initial: &initial}
		initN, e := size(pending)
		if e != nil {
			return e
		}
		// The projected final row is included even during Creating, which
		// conservatively over-reserves; INITIALIZING replaces that row.
		keepExtra(creating - 4) // null Creating in the projected state
		keepExtra(initN - n)
		return nil
	}
	if s.Creating != nil {
		if err = add(*s.Creating); err != nil {
			return err
		}
	}
	for _, c := range s.Collections {
		for _, p := range c.latestPins() {
			if err = add(rootCreation{Path: filepath.Join(c.Path, p.Strand), Repository: c.Repository, Strand: p.Strand, Revision: p.Revision, Principal: c.Principal, Authority: c.Authority, Profile: c.Profile}); err != nil {
				return err
			}
		}
	}
	if extra > limit-total {
		return history.ErrLimit
	}
	return nil
}

func publishCollectionPlan(reg *RecordDir, s registryState, raw []byte, limit int) error {
	if err := registryCapacity(s, limit); err != nil {
		return err
	}
	return publishCollection(reg, s, raw)
}
