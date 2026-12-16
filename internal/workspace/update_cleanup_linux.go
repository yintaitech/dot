//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

// Cleanup is selected in the same durable READY publication as the new
// base. It authorizes only these now-unreachable protected artifacts,
// never the live tree or an unrecognized generation.
type updateCleanup struct {
	Kind     string          `json:"kind"`
	Journal  artifactRef     `json:"journal"`
	Old      *baseRef        `json:"old"`
	Retired  *artifactRef    `json:"retired"`
	Progress *checkoutLogRef `json:"directory_progress,omitempty"`
}

func (c *updateCleanup) valid(s stateRecord) bool {
	if c == nil {
		return true
	}
	return s.Phase == "READY" && s.Base != nil && c.Journal.valid() && c.Journal.ID == s.Base.Generation.ID &&
		s.Package == nil && s.Pending == nil && s.Transition == nil && s.Disposition == nil && s.Rejected == nil && (s.Deferred == nil || c.Kind == "restore") && c.Retired.valid() && c.Progress.valid() && (c.Progress == nil || c.Kind == "checkout") &&
		(c.Kind == "restore" && c.Old == nil || c.Kind == "checkout" && c.Old == nil && c.Retired == nil || c.Kind == "update" && c.Old != nil && c.Old.valid() &&
			c.Old.Generation.ID != s.Base.Generation.ID)
}

func optionalChild(parent *Root, name string) (*Root, error) {
	r, err := openChild(parent, name)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	return r, err
}

func removeProtected(parent *Root, name string, flags int) error {
	if err := parent.Check(); err != nil {
		return err
	}
	if err := unix.Unlinkat(parent.fd, name, flags); err != nil {
		return err
	}
	return syncDir(parent)
}

// A partially reclaimed tree may contain only a subset of the exact
// manifest and its structural directories. Validate all survivors before
// removing anything; retain the manifest until the files directory is gone.
func reclaimOldGeneration(ctx context.Context, parent *Root, s stateRecord, ref baseRef) error {
	g, err := optionalChild(parent, ref.Generation.ID)
	if err != nil {
		return err
	}
	if g == nil {
		return syncDir(parent)
	}
	defer g.Close()
	names, err := g.List(".", 2)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return removeProtected(parent, ref.Generation.ID, unix.AT_REMOVEDIR)
	}
	if len(names) == 1 && names[0] != "manifest" ||
		len(names) == 2 && (names[0] != "files" || names[1] != "manifest") {
		return ErrUnsafe
	}
	raw, err := g.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil {
		return err
	}
	old := s
	old.Base = &ref
	entries, err := verifyManifest(raw, old)
	if err != nil {
		return err
	}
	if err := syncFileBytes(g, "manifest", raw); err != nil {
		return err
	}
	if len(names) == 2 {
		tree, err := openChild(g, "files")
		if err != nil {
			return err
		}
		defer tree.Close()
		if err := reclaimTree(ctx, tree, entries); err != nil {
			return err
		}
		if err := removeProtected(g, "files", unix.AT_REMOVEDIR); err != nil {
			return err
		}
	}
	if err := removeProtected(g, "manifest", 0); err != nil {
		return err
	}
	return removeProtected(parent, ref.Generation.ID, unix.AT_REMOVEDIR)
}

// Resume only an explicit postpublication cleanup selected by READY.
// There is no generic recursive removal of unknown protected data.
func finishUpdateCleanup(ctx context.Context, d *RecordDir, s stateRecord) error {
	if s.Cleanup == nil {
		return nil
	}
	if !d.exclusive || d.uncertain || !s.Cleanup.valid(s) {
		return ErrUnsafe
	}
	raw, err := encodeState(s)
	if err != nil {
		return err
	}
	if _, err := syncTarget(ctx, d, s, *s.Base); err != nil {
		return err
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return err
	}
	c := s.Cleanup
	stage, err := optionalChild(d.root, c.Kind)
	if err != nil {
		return err
	}
	var hasJournal, hasProgress bool
	if stage != nil {
		defer stage.Close()
		names, err := stage.List(".", 2)
		if err != nil {
			return err
		}
		if len(names) == 2 {
			if c.Kind != "checkout" || c.Progress == nil || names[0] != checkoutLogName || names[1] != "intent" {
				return ErrUnsafe
			}
			n, _ := parseDecimal(c.Progress.Count)
			j, _, err := openCheckoutLog(stage, c.Journal.Digest, n, c.Progress.Digest, false)
			if err != nil {
				return err
			}
			j.close()
			hasProgress = true
			names = names[1:]
		}
		if len(names) == 1 {
			if names[0] != "intent" {
				return ErrUnsafe
			}
			payload, err := stage.ReadFile("intent", history.MaxAssetBytes)
			if err != nil || digestText(payload) != c.Journal.Digest {
				return ErrUnsafe
			}
			if err := syncFileBytes(stage, "intent", payload); err != nil {
				return err
			}
			if c.Kind == "update" {
				var in updateIntent
				if decodeStrictJSON(payload, &in) != nil || !sameUpdateJSON(in.Old, *c.Old) ||
					!sameUpdateJSON(in.Target, *s.Base) || !sameJSON(in.Retired, c.Retired) || in.Root != s.Root || in.Workspace != s.Workspace {
					return ErrUnsafe
				}
			} else if c.Kind == "restore" {
				var in updateIntent
				if decodeStrictJSON(payload, &in) != nil || !in.Restore || !sameUpdateJSON(in.Old, *s.Base) ||
					!sameUpdateJSON(in.Target, *s.Base) || !sameJSON(in.Retired, c.Retired) ||
					in.Root != s.Root || in.Workspace != s.Workspace {
					return ErrUnsafe
				}
			} else {
				var in checkoutIntent
				if decodeStrictJSON(payload, &in) != nil || !sameUpdateJSON(in.Target, *s.Base) ||
					in.Root != s.Root || in.Workspace != s.Workspace {
					return ErrUnsafe
				}
			}
			hasJournal = true
		}
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		return err
	}
	defer gens.Close()
	names, err := gens.List(".", 2)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != s.Base.Generation.ID && (c.Old == nil || n != c.Old.Generation.ID || !hasJournal) {
			return ErrUnsafe
		}
	}
	if c.Retired != nil {
		parent, err := openChild(d.root, "packages")
		if err != nil {
			return err
		}
		defer parent.Close()
		names, err := parent.List(".", 1)
		if err != nil || len(names) == 1 && names[0] != c.Retired.ID {
			return ErrUnsafe
		}
		if len(names) == 1 {
			if !hasJournal {
				return ErrUnsafe
			}
			old := s
			if c.Old != nil {
				old.Base = c.Old
			}
			files, err := syncTarget(ctx, d, old, *old.Base)
			if err != nil {
				return err
			}
			if err := reclaimFrozenPackage(ctx, parent, old, *c.Retired, files); err != nil {
				return err
			}
		}
		if err := syncDir(parent); err != nil {
			return err
		}
	}
	if c.Old != nil {
		if err := reclaimOldGeneration(ctx, gens, s, *c.Old); err != nil {
			return err
		}
	}
	if stage != nil {
		if hasJournal {
			if hasProgress {
				if err := removeProtected(stage, checkoutLogName, 0); err != nil {
					return err
				}
			}
			if err := removeProtected(stage, "intent", 0); err != nil {
				return err
			}
		}
		if err := removeProtected(d.root, c.Kind, unix.AT_REMOVEDIR); err != nil {
			return err
		}
	}
	if err := syncDir(gens); err != nil {
		return err
	}
	if err := syncDir(d.root); err != nil {
		return err
	}
	names, err = gens.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
		return ErrUnsafe
	}
	s.Cleanup = nil
	next, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(next)
}

// A complete journal staged before MATERIALIZING publication may be
// adopted only with the exact old association and original live tree.
// Incomplete generations/journals retain their evidence and block.
func recoverStagedUpdate(ctx context.Context, d *RecordDir, live *Root, s stateRecord, revision string) (bool, error) {
	return recoverStagedTransition(ctx, d, live, s, revision, false)
}

func recoverStagedTransition(ctx context.Context, d *RecordDir, live *Root, s stateRecord, revision string, restore bool) (bool, error) {
	stage, err := optionalChild(d.root, transitionDirectory(restore))
	if err != nil {
		return false, err
	}
	if stage == nil {
		gens, err := openChild(d.root, "generations")
		if err != nil {
			return false, err
		}
		defer gens.Close()
		names, err := gens.List(".", 1)
		if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
			return false, ErrUnsafe
		}
		return false, nil
	}
	defer stage.Close()
	raw, err := stage.ReadFile("intent", history.MaxAssetBytes)
	if err != nil {
		return false, err
	}
	var in updateIntent
	if decodeStrictJSON(raw, &in) != nil || in.Version != 1 || in.Restore != restore || in.Workspace != s.Workspace || in.Root != s.Root ||
		!sameUpdateJSON(in.Old, *s.Base) || !sameJSON(in.Retired, updateRetired(s)) ||
		!sameJSON(in.OldCarry, s.Carry) || !sameJSON(in.OldRule, s.DeferredRule) || !in.Target.valid() || (in.Target.Generation.ID == in.Old.Generation.ID) != restore ||
		revision != "" && revision != in.Target.Revision {
		return false, ErrUnsafe
	}
	canonical, err := json.Marshal(in)
	if err != nil || !bytes.Equal(raw, canonical) {
		return false, ErrUnsafe
	}
	base, err := syncTarget(ctx, d, s, in.Old)
	if err != nil {
		return false, err
	}
	target, err := syncTarget(ctx, d, s, in.Target)
	if err != nil {
		return false, err
	}
	if err := verifyUpdateRetired(ctx, d, s, in.Retired, base); err != nil {
		return false, err
	}
	if err := checkTransitionProjection(in, base, target); err != nil {
		return false, err
	}
	nodes, err := updateExpected(in, 0)
	if err != nil {
		return false, err
	}
	if err := verifyUpdateTree(ctx, live, nodes); err != nil {
		return false, err
	}
	want := map[string]bool{"intent": true}
	for i, a := range in.Plan.Actions {
		if a.Kind != "MKDIR" {
			continue
		}
		name := "dir-" + decimalText(uint64(i))
		dir, err := openChild(stage, name)
		if err != nil {
			return false, err
		}
		if a.Dir == nil || rootRecord(dir.id) != *a.Dir {
			dir.Close()
			return false, ErrUnsafe
		}
		_, err = dir.List(".", 0)
		if err == nil {
			err = syncDir(dir)
		}
		dir.Close()
		if err != nil {
			return false, err
		}
		want[name] = true
	}
	names, err := stage.List(".", len(want))
	if err != nil || len(names) != len(want) {
		return false, ErrUnsafe
	}
	for _, n := range names {
		if !want[n] {
			return false, ErrUnsafe
		}
	}
	if err := syncFileBytes(stage, "intent", raw); err != nil {
		return false, err
	}
	if err := syncDir(stage); err != nil {
		return false, err
	}
	if err := syncDir(d.root); err != nil {
		return false, err
	}
	selected, err := encodeState(s)
	if err != nil {
		return false, err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return false, err
	}
	s.Phase = "MATERIALIZING"
	s.Restoring = restore
	s.Package, s.Rejected = nil, nil
	s.Transition = &artifactRef{in.Target.Generation.ID, digestText(raw)}
	cursor := "0"
	s.UpdateCursor = &cursor
	next, err := encodeState(s)
	if err != nil {
		return false, err
	}
	if err := d.ReplaceRecord(next); err != nil {
		return false, err
	}
	return true, nil
}

// reclaimTree checks all surviving bytes against a trusted manifest before
// unlinking any of them. It is restartable after partial reclamation.
func reclaimTree(ctx context.Context, tree *Root, entries map[string]history.Entry) error {
	dirs := map[string]bool{}
	for p := range entries {
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	type removal struct {
		path string
		dir  bool
	}
	ordered := []removal{}
	count := 0
	var inspect func(string) error
	inspect = func(path string) error {
		children, err := tree.List(path, history.MaxEntries-count)
		if err != nil {
			return err
		}
		count += len(children)
		for _, n := range children {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := n
			if path != "." {
				p = path + "/" + n
			}
			if dirs[p] {
				if err := inspect(p); err != nil {
					return err
				}
				ordered = append(ordered, removal{p, true})
				continue
			}
			e, ok := entries[p]
			if !ok {
				return ErrUnsafe
			}
			data, err := tree.ReadFile(p, e.Content.Length)
			if err != nil || history.CheckContent(e.Content, data) != nil {
				return history.ErrIntegrity
			}
			ordered = append(ordered, removal{p, false})
		}
		return nil
	}
	if err := inspect("."); err != nil {
		return err
	}
	for _, a := range ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir, err := openChild(tree, filepath.Dir(a.path))
		if err != nil {
			return err
		}
		flags := 0
		if a.dir {
			flags = unix.AT_REMOVEDIR
		} else {
			e := entries[a.path]
			data, err := tree.ReadFile(a.path, e.Content.Length)
			if err != nil || history.CheckContent(e.Content, data) != nil {
				dir.Close()
				return ErrUnsafe
			}
		}
		err = removeProtected(dir, filepath.Base(a.path), flags)
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
