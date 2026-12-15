//go:build linux

package workspace

import (
	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
	"path/filepath"
	"sort"
	"strings"
)

func validCollections(s registryState) bool {
	if len(s.Collections) > history.MaxEntries {
		return false
	}
	paths := map[string]collectionRecord{}
	ids := map[string]bool{}
	for i, c := range s.Collections {
		if !c.valid() || ids[c.ID] || i > 0 && s.Collections[i-1].Path >= c.Path {
			return false
		}
		ids[c.ID] = true
		paths[c.Path] = c
	}
	for _, c := range s.Collections {
		for p := filepath.Dir(c.Path); p != "/"; p = filepath.Dir(p) {
			if _, ok := paths[p]; ok {
				return false
			}
		}
	}
	for _, e := range s.Entries {
		if _, ok := paths[e.RootPath]; ok {
			return false
		}
		for p := filepath.Dir(e.RootPath); p != "/"; p = filepath.Dir(p) {
			if c, ok := paths[p]; ok && (c.Root == nil || !c.member(e.RootPath)) {
				return false
			}
		}
		// An ordinary registered Strand may not be an ancestor of a collection.
		j := sort.Search(len(s.Collections), func(i int) bool { return s.Collections[i].Path >= e.RootPath+"/" })
		if j < len(s.Collections) && strings.HasPrefix(s.Collections[j].Path, e.RootPath+"/") {
			return false
		}
	}
	if s.Creating != nil {
		for _, c := range s.Collections {
			if !disjoint(c.Path, s.Creating.Path) && (c.Root == nil || !c.member(s.Creating.Path) || c.Repository != s.Creating.Repository || c.Authority != s.Creating.Authority || c.Principal != s.Creating.Principal || c.Profile != s.Creating.Profile || filepath.Base(s.Creating.Path) != s.Creating.Strand) {
				return false
			}
		}
	}
	return true
}

func collectionAt(s registryState, path string) int {
	i := sort.Search(len(s.Collections), func(i int) bool { return s.Collections[i].Path >= path })
	if i < len(s.Collections) && s.Collections[i].Path == path {
		return i
	}
	return -1
}
func publishCollection(reg *RecordDir, s registryState, raw []byte) error {
	next, err := encodeRegistry(s)
	if err != nil {
		return err
	}
	if err = reg.syncSelectedRecord(raw); err != nil {
		return err
	}
	return reg.ReplaceRecord(next)
}

// Create an empty collection container using durable reservation + staged
// inode + no-replace rename, without registering the container as a Strand.
func createCollectionRoot(reg *RecordDir, s registryState, raw []byte, i int, h CheckoutHost) (RootIdentity, error) {
	var zero RootIdentity
	c := &s.Collections[i]
	if filepath.Dir(c.Path) != h.WorkspaceParent || c.Parent != rootRecord(h.WorkspaceParentID) {
		return zero, ErrUnsafe
	}
	if c.Root != nil {
		return collectionRoot(*c)
	}
	parent, err := OpenRoot(h.WorkspaceParent, h.WorkspaceParentID)
	if err != nil {
		return zero, err
	}
	defer parent.Close()
	name := filepath.Base(c.Path)
	temp := "repo-" + c.ID
	staged, err := rootIfExists(reg.root, temp)
	if err != nil {
		return zero, err
	}
	if staged != nil {
		defer staged.Close()
	}
	live, err := rootIfExists(parent, name)
	if err != nil {
		return zero, err
	}
	if live != nil {
		defer live.Close()
	}
	if staged != nil && live != nil {
		return zero, ErrUnsafe
	}
	if c.Staged == nil {
		if live != nil {
			return zero, ErrUnsafe
		}
		if staged == nil {
			staged, err = mkdirGeneration(reg.root, temp)
			if err != nil {
				return zero, err
			}
			defer staged.Close()
		}
		if _, err = staged.List(".", 0); err != nil {
			return zero, err
		}
		if err = syncDir(staged); err != nil {
			return zero, err
		}
		if err = syncDir(reg.root); err != nil {
			return zero, err
		}
		id := rootRecord(staged.id)
		c.Staged = &id
		if err = publishCollection(reg, s, raw); err != nil {
			return zero, err
		}
		raw, err = reg.ReadRecord()
		if err != nil {
			return zero, err
		}
	}
	if staged != nil {
		if rootRecord(staged.id) != *c.Staged {
			return zero, ErrUnsafe
		}
		if _, err = staged.List(".", 0); err != nil {
			return zero, err
		}
		if err = parent.Check(); err != nil {
			return zero, err
		}
		if err = reg.root.Check(); err != nil {
			return zero, err
		}
		if err = unix.Renameat2(reg.root.fd, temp, parent.fd, name, unix.RENAME_NOREPLACE); err != nil {
			return zero, err
		}
		live, err = openChild(parent, name)
		if err != nil {
			return zero, err
		}
		defer live.Close()
	}
	if live == nil || rootRecord(live.id) != *c.Staged {
		return zero, ErrUnsafe
	}
	if _, err = live.List(".", 0); err != nil {
		return zero, err
	}
	for _, r := range []*Root{live, parent, reg.root} {
		if err = syncDir(r); err != nil {
			return zero, err
		}
	}
	c.Root = c.Staged
	c.Staged = nil
	if err = publishCollection(reg, s, raw); err != nil {
		return zero, err
	}
	return live.id, nil
}
