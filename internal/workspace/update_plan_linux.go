//go:build linux

package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

// updatePlan is an observation under the protected workspace lock and
// trusted editor quiescence, not a durable intent or mutation permission.
// Both manifests must already be bound to verified scope and revision pins.
type updatePlan struct {
	Actions   []updateAction
	Carry     []string
	Visible   []preservedFile
	Entries   int
	Inventory []updateNode
}

type updateAction struct {
	Kind   string
	Path   string
	Before *history.Content
	After  *history.Content
	Dir    *diskRoot
}

type preservedFile struct {
	Path    string
	Content history.Content
}

type observedNode struct {
	kind  uint32
	dir   diskRoot
	stamp string
}

// An inventory binds all observed paths and retained directory identities.
// Ignored leaves are not opened for content unless the target exposes them.
type updateNode struct {
	Path    string
	Kind    uint32
	Dir     *diskRoot
	Stamp   string
	Content *history.Content
	Pruned  bool
}

func updateStamp(st unix.Stat_t) string {
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d:%d:%d", st.Dev, st.Ino, st.Mode, st.Nlink,
		st.Size, st.Mtim.Sec, st.Mtim.Nsec, st.Ctim.Sec, st.Ctim.Nsec)
}

func ancestorSet(files map[string]store.File) map[string]bool {
	out := map[string]bool{}
	for p := range files {
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			out[d] = true
		}
	}
	return out
}

func validateUpdateFiles(files map[string]store.File) error {
	if files == nil {
		return history.ErrIntegrity
	}
	m := make(map[string]history.Entry, len(files))
	for p, f := range files {
		m[p] = f.Entry
	}
	if err := history.ValidateManifest(m); err != nil {
		return err
	}
	for _, f := range files {
		if err := history.CheckContent(f.Entry.Content, f.Bytes); err != nil {
			return err
		}
	}
	_, err := store.ParseIgnore(files[".dotignore"].Bytes)
	return err
}

// planUpdate enumerates required current topology including ignored
// obstructions and newly visible branches. A branch ignored under both
// rule sets may be pruned only when no base or target path needs it.
// Carry entries under a pruned branch are retained conservatively.
func planUpdate(ctx context.Context, live *Root, base, target map[string]store.File, carry []string, deferred []byte) (*updatePlan, error) {
	return planTransition(ctx, live, base, target, carry, deferred, false)
}

func planTransition(ctx context.Context, live *Root, base, target map[string]store.File, carry []string, deferred []byte, restore bool) (*updatePlan, error) {
	if err := validateUpdateFiles(base); err != nil {
		return nil, err
	}
	if err := validateUpdateFiles(target); err != nil {
		return nil, err
	}
	if carry == nil {
		carry = []string{}
	}
	if !restore {
		clean, err := live.Scan(ctx, base, carry, deferred)
		if err != nil {
			return nil, err
		}
		if len(clean.Changes) != 0 {
			return nil, ErrUnsafe
		}
	}
	oldRules, err := store.ParseIgnore(base[".dotignore"].Bytes)
	if err != nil {
		return nil, err
	}
	newRules, err := store.ParseIgnore(target[".dotignore"].Bytes)
	if err != nil {
		return nil, err
	}
	q, err := store.ParseIgnore(deferred)
	if err != nil {
		return nil, err
	}
	oldDirs := ancestorSet(base)
	newDirs := ancestorSet(target)
	nodes := map[string]observedNode{}
	pruned := map[string]bool{}
	// Descendants of any target-file obstruction must be inspected even
	// when ignored under both rule sets: never remove unrelated children.
	var walk func(string, bool) error
	walk = func(parent string, obstructed bool) error {
		names, err := live.List(parent, history.MaxEntries-len(nodes))
		if err != nil {
			return err
		}
		for _, n := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(nodes) >= history.MaxEntries {
				return history.ErrLimit
			}
			p := n
			if parent != "." {
				p = parent + "/" + n
			}
			fd, err := live.open(p, unix.O_PATH|unix.O_NOFOLLOW)
			if err != nil {
				return err
			}
			st, err := stat(fd)
			if err != nil {
				unix.Close(fd)
				return err
			}
			node := observedNode{kind: st.Mode & unix.S_IFMT, stamp: updateStamp(st)}
			if node.kind == unix.S_IFDIR {
				id, err := identity(fd)
				if err != nil {
					unix.Close(fd)
					return err
				}
				node.dir = rootRecord(id)
			}
			unix.Close(fd)
			nodes[p] = node
			if node.kind != unix.S_IFDIR {
				continue
			}
			_, targetFile := target[p]
			block := obstructed || targetFile
			if !block && !oldDirs[p] && !newDirs[p] && oldRules.ExcludesDirectory(p) && newRules.ExcludesDirectory(p) {
				pruned[p] = true
				continue
			}
			if err := walk(p, block); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(".", false); err != nil {
		return nil, err
	}
	removeFiles := map[string]bool{}
	removeDirs := map[string]bool{}
	createDirs := map[string]bool{}
	install := map[string]bool{}
	for p := range base {
		if _, keep := target[p]; !keep {
			removeFiles[p] = true
		}
	}
	for p := range newDirs {
		node, exists := nodes[p]
		if !exists {
			createDirs[p] = true
			continue
		}
		if node.kind == unix.S_IFDIR {
			continue
		}
		// Only an obsolete managed regular file may become a directory.
		if node.kind != unix.S_IFREG || !removeFiles[p] {
			return nil, ErrUnsafe
		}
		createDirs[p] = true
	}
	for p, f := range target {
		node, exists := nodes[p]
		old, tracked := base[p]
		if exists {
			switch {
			case tracked && node.kind == unix.S_IFREG:
				if old.Entry.Content != f.Entry.Content {
					install[p] = true
				}
			case node.kind == unix.S_IFDIR && oldDirs[p]:
				removeDirs[p] = true
				install[p] = true
			default:
				// Never adopt an ignored path, even with identical bytes.
				return nil, ErrUnsafe
			}
		} else {
			if tracked {
				return nil, ErrUnsafe
			}
			install[p] = true
		}
	}
	// Locate each observed descendant of an obstructing target directory
	// by walking bounded path ancestors. Reject unrelated empty dirs too.
	for p, node := range nodes {
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			if !removeDirs[d] {
				continue
			}
			if node.kind == unix.S_IFDIR && oldDirs[p] {
				removeDirs[p] = true
			} else if node.kind != unix.S_IFREG || !removeFiles[p] {
				return nil, ErrUnsafe
			}
			break
		}
	}
	// Each removal directory has exactly the observed children. Any
	// preserved entry below it would be a collision, never a cleanup task.
	out := &updatePlan{Actions: []updateAction{}, Carry: []string{}, Visible: []preservedFile{}}
	sorted := func(set map[string]bool, deepest bool) []string {
		paths := make([]string, 0, len(set))
		for p := range set {
			paths = append(paths, p)
		}
		sort.Slice(paths, func(i, j int) bool {
			a, b := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
			if a != b {
				if deepest {
					return a > b
				}
				return a < b
			}
			return paths[i] < paths[j]
		})
		return paths
	}
	for _, p := range sorted(removeFiles, true) {
		old := base[p].Entry.Content
		out.Actions = append(out.Actions, updateAction{Kind: "DELETE", Path: p, Before: &old})
	}
	for _, p := range sorted(removeDirs, true) {
		id := nodes[p].dir
		out.Actions = append(out.Actions, updateAction{Kind: "RMDIR", Path: p, Dir: &id})
	}
	for _, p := range sorted(createDirs, false) {
		out.Actions = append(out.Actions, updateAction{Kind: "MKDIR", Path: p})
	}
	adds := make([]string, 0, len(install))
	for p := range install {
		adds = append(adds, p)
	}
	sort.Strings(adds)
	for _, p := range adds {
		after := target[p].Entry.Content
		a := updateAction{Kind: "INSTALL", Path: p, After: &after}
		if old, ok := base[p]; ok {
			content := old.Entry.Content
			a.Before = &content
		}
		out.Actions = append(out.Actions, a)
	}
	// Project the full required final topology. All observed untracked
	// files/directories outside destructive actions remain in place.
	projected := map[string]bool{}
	for p := range nodes {
		if !removeFiles[p] && !removeDirs[p] {
			projected[p] = true
		}
	}
	for p := range target {
		projected[p] = true
	}
	for p := range newDirs {
		projected[p] = true
	}
	if len(projected) > history.MaxEntries {
		return nil, history.ErrLimit
	}
	out.Entries = len(projected)
	e := map[string]bool{}
	for _, p := range carry {
		if _, tracked := target[p]; tracked {
			continue
		}
		if node, ok := nodes[p]; ok && node.kind == unix.S_IFREG && !removeFiles[p] {
			e[p] = true
			continue
		}
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			if pruned[d] {
				e[p] = true
				break
			}
		}
	}
	var total uint64
	for _, f := range target {
		total += f.Entry.Content.Length
	}
	for p, node := range nodes {
		if node.kind == unix.S_IFDIR || removeFiles[p] {
			continue
		}
		if _, tracked := target[p]; tracked {
			continue
		}
		if newRules.ExcludesLeaf(p) {
			continue
		}
		if node.kind != unix.S_IFREG {
			return nil, ErrUnsafe
		}
		if len(target)+len(out.Visible) >= history.MaxLiveAssets {
			return nil, history.ErrLimit
		}
		data, err := live.ReadFile(p, min(uint64(history.MaxAssetBytes), uint64(history.MaxLiveBytes)-total))
		if err != nil {
			return nil, err
		}
		total += uint64(len(data))
		c := history.Content{Length: uint64(len(data)), Digest: binding.Hash(data)}
		out.Visible = append(out.Visible, preservedFile{p, c})
		if oldRules.ExcludesLeaf(p) || q.ExcludesLeaf(p) {
			e[p] = true
		}
	}
	if len(e) > history.MaxLiveAssets {
		return nil, history.ErrLimit
	}
	for p := range e {
		out.Carry = append(out.Carry, p)
	}
	sort.Strings(out.Carry)
	sort.Slice(out.Visible, func(i, j int) bool { return out.Visible[i].Path < out.Visible[j].Path })
	visible := map[string]history.Content{}
	for _, f := range out.Visible {
		visible[f.Path] = f.Content
	}
	out.Inventory = make([]updateNode, 0, len(nodes))
	for p, n := range nodes {
		item := updateNode{Path: p, Kind: n.kind, Pruned: pruned[p]}
		if n.kind == unix.S_IFDIR {
			id := n.dir
			item.Dir = &id
		} else if f, tracked := base[p]; tracked {
			c := f.Entry.Content
			item.Content = &c
		} else {
			item.Stamp = n.stamp
			if c, exposed := visible[p]; exposed {
				item.Content = &c
			}
		}
		out.Inventory = append(out.Inventory, item)
	}
	sort.Slice(out.Inventory, func(i, j int) bool { return out.Inventory[i].Path < out.Inventory[j].Path })
	if err := live.Check(); err != nil {
		return nil, err
	}
	return out, nil
}
