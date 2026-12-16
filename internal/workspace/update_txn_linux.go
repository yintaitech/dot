//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

type updateIntent struct {
	Version   int
	Restore   bool `json:",omitempty"`
	Workspace string
	Root      diskRoot
	Old       baseRef
	Target    baseRef
	Plan      updatePlan
	Retired   *artifactRef
	OldCarry  []string
	OldRule   *deferredRule
}

func sameUpdateJSON(a, b any) bool {
	x, e := json.Marshal(a)
	y, f := json.Marshal(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

func verifyUpdateNode(live *Root, n updateNode) error {
	fd, err := live.open(n.Path, unix.O_PATH|unix.O_NOFOLLOW)
	if err != nil {
		return err
	}
	st, err := stat(fd)
	unix.Close(fd)
	if err != nil || st.Mode&unix.S_IFMT != n.Kind {
		return ErrUnsafe
	}
	if n.Kind == unix.S_IFDIR {
		dir, err := openChild(live, n.Path)
		if err != nil {
			return err
		}
		defer dir.Close()
		if n.Dir == nil || rootRecord(dir.id) != *n.Dir {
			return ErrUnsafe
		}
		return nil
	}
	if n.Stamp != "" && n.Stamp != updateStamp(st) {
		return ErrUnsafe
	}
	if n.Content != nil {
		data, err := live.ReadFile(n.Path, n.Content.Length)
		if err != nil || history.CheckContent(*n.Content, data) != nil {
			return ErrUnsafe
		}
		// Only managed bytes are resynchronized; ignored data is not
		// copied into protected storage or interpreted as accepted history.
		if n.Stamp == "" {
			return syncFileBytes(live, n.Path, data)
		}
	}
	return nil
}

// Verify the exact projected physical topology. Pruned directories are
// still identity-bound but their ignored descendants are not inspected.
func verifyUpdateTree(ctx context.Context, live *Root, nodes map[string]updateNode) error {
	seen := map[string]bool{}
	var walk func(string) error
	walk = func(parent string) error {
		names, err := live.List(parent, history.MaxEntries-len(seen))
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := name
			if parent != "." {
				p = parent + "/" + name
			}
			n, ok := nodes[p]
			if !ok || seen[p] {
				return ErrUnsafe
			}
			seen[p] = true
			if err := verifyUpdateNode(live, n); err != nil {
				return err
			}
			if n.Kind == unix.S_IFDIR && !n.Pruned {
				if err := walk(p); err != nil {
					return err
				}
			}
		}
		dir, err := openChild(live, parent)
		if err != nil {
			return err
		}
		defer dir.Close()
		return syncDir(dir)
	}
	if err := walk("."); err != nil {
		return err
	}
	if len(seen) != len(nodes) {
		return ErrUnsafe
	}
	return live.Check()
}

func advanceUpdate(nodes map[string]updateNode, a updateAction) error {
	if history.ValidatePath(a.Path) != nil {
		return ErrUnsafe
	}
	if parent := filepath.Dir(a.Path); parent != "." {
		n, ok := nodes[parent]
		if !ok || n.Kind != unix.S_IFDIR || n.Pruned {
			return ErrUnsafe
		}
	}
	n, exists := nodes[a.Path]
	switch a.Kind {
	case "DELETE":
		if !exists || n.Kind != unix.S_IFREG || n.Stamp != "" || n.Content == nil || a.Before == nil ||
			*n.Content != *a.Before || a.After != nil || a.Dir != nil {
			return ErrUnsafe
		}
		delete(nodes, a.Path)
	case "RMDIR":
		if !exists || n.Kind != unix.S_IFDIR || n.Pruned || n.Dir == nil || a.Dir == nil ||
			*n.Dir != *a.Dir || a.Before != nil || a.After != nil {
			return ErrUnsafe
		}
		for p := range nodes {
			if strings.HasPrefix(p, a.Path+"/") {
				return ErrUnsafe
			}
		}
		delete(nodes, a.Path)
	case "MKDIR":
		if exists || a.Dir == nil || !a.Dir.valid() || a.Before != nil || a.After != nil {
			return ErrUnsafe
		}
		nodes[a.Path] = updateNode{Path: a.Path, Kind: unix.S_IFDIR, Dir: a.Dir}
	case "INSTALL":
		if a.After == nil || a.Dir != nil || exists != (a.Before != nil) {
			return ErrUnsafe
		}
		if exists && (n.Kind != unix.S_IFREG || n.Stamp != "" || n.Content == nil || *n.Content != *a.Before ||
			*a.Before == *a.After) {
			return ErrUnsafe
		}
		nodes[a.Path] = updateNode{Path: a.Path, Kind: unix.S_IFREG, Content: a.After}
	default:
		return ErrUnsafe
	}
	return nil
}

func updateExpected(in updateIntent, cursor int) (map[string]updateNode, error) {
	if cursor < 0 || cursor > len(in.Plan.Actions) || in.Plan.Inventory == nil || len(in.Plan.Inventory) > history.MaxEntries {
		return nil, ErrUnsafe
	}
	nodes := make(map[string]updateNode, len(in.Plan.Inventory))
	prev := ""
	for _, n := range in.Plan.Inventory {
		if n.Path <= prev || history.ValidatePath(n.Path) != nil ||
			(n.Kind == unix.S_IFDIR && (n.Dir == nil || !n.Dir.valid() || n.Content != nil || n.Stamp != "")) ||
			(n.Kind != unix.S_IFDIR && (n.Dir != nil || n.Pruned || n.Content == nil && n.Stamp == "")) {
			return nil, ErrUnsafe
		}
		prev = n.Path
		nodes[n.Path] = n
	}
	for _, a := range in.Plan.Actions[:cursor] {
		if err := advanceUpdate(nodes, a); err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

func checkUpdateProjection(in updateIntent, base, target map[string]store.File) error {
	initial, err := updateExpected(in, 0)
	if err != nil {
		return err
	}
	for p, f := range base {
		n, ok := initial[p]
		if !ok || n.Stamp != "" || n.Kind != unix.S_IFREG || n.Content == nil || *n.Content != f.Entry.Content {
			return ErrUnsafe
		}
	}
	for p, n := range initial {
		if n.Kind != unix.S_IFDIR && n.Stamp == "" {
			if _, ok := base[p]; !ok {
				return ErrUnsafe
			}
		}
	}
	final, err := updateExpected(in, len(in.Plan.Actions))
	if err != nil || len(final) != in.Plan.Entries {
		return ErrUnsafe
	}
	for p, f := range target {
		n, ok := final[p]
		if !ok || n.Stamp != "" || n.Kind != unix.S_IFREG || n.Content == nil || *n.Content != f.Entry.Content {
			return ErrUnsafe
		}
	}
	for p, n := range final {
		if n.Kind != unix.S_IFDIR && n.Stamp == "" {
			if _, ok := target[p]; !ok {
				return ErrUnsafe
			}
		}
	}
	for p, n := range initial {
		if n.Stamp != "" || n.Pruned {
			if now, ok := final[p]; !ok || !sameUpdateJSON(now, n) {
				return ErrUnsafe
			}
		}
	}
	for _, v := range in.Plan.Visible {
		n, ok := final[v.Path]
		if !ok || n.Stamp == "" || n.Content == nil || *n.Content != v.Content {
			return ErrUnsafe
		}
	}
	return nil
}

func stageUpdateTarget(ctx context.Context, d *RecordDir, s stateRecord, ref *baseRef, manifest []byte, files map[string]store.File) (*baseRef, error) {
	parent, err := openChild(d.root, "generations")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
		return nil, ErrUnsafe
	}
	g, err := mkdirGeneration(parent, ref.Generation.ID)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	tree, err := mkdirGeneration(g, "files")
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	if err := writeGenerationTree(ctx, tree, files); err != nil {
		return nil, err
	}
	if err := newGenerationFile(g, "manifest", manifest); err != nil {
		return nil, err
	}
	if err := syncDir(g); err != nil {
		return nil, err
	}
	if err := syncDir(parent); err != nil {
		return nil, err
	}
	if _, err := syncTarget(ctx, d, s, *ref); err != nil {
		return nil, err
	}
	return ref, nil
}

// beginUpdate publishes the exact old/target refs, original topology and
// canonical operations before any live mutation. The target is a verified
// remote result, never inferred from a local file or a later head.
func beginUpdate(ctx context.Context, d *RecordDir, live *Root, pin history.UUID, sequence uint64, digest binding.Digest, target map[string]store.File) error {
	return beginTransition(ctx, d, live, pin, sequence, digest, target, false)
}

func beginTransition(ctx context.Context, d *RecordDir, live *Root, pin history.UUID, sequence uint64, digest binding.Digest, target map[string]store.File, restore bool) error {
	if d.lock < 0 || !d.exclusive || d.uncertain {
		return ErrUnsafe
	}
	selected, err := d.ReadRecord()
	if err != nil {
		return err
	}
	s, err := decodeState(selected)
	if err != nil || s.Phase != "READY" || s.Base == nil || s.RetiredPackage != nil ||
		s.Disposition != nil || s.Cleanup != nil || s.CommitCleanup ||
		!s.matchesLive(live) {
		return ErrUnsafe
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return err
	}
	if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return err
	}
	var plan *updatePlan
	if restore {
		target = base
		plan, err = planRestore(ctx, live, s, base)
		if err == nil && len(plan.Actions) == 0 && updateRetired(s) == nil {
			return nil
		}
	} else {
		plan, err = planUpdate(ctx, live, base, target, s.Carry, deferredBytes(s))
	}
	if err != nil {
		return err
	}
	// Encode a conservative complete intent before creating any stage or
	// generation. Only the directory identities of MKDIR actions are
	// unknown: each decimal uint64 has at most 20 digits. Keep the real
	// target identity and all other bytes exact, never persist placeholders.
	ref := s.Base
	var manifest []byte
	if !restore {
		ref, manifest, err = prepareBase(s, pin, sequence, digest, target)
		if err != nil {
			return err
		}
	}
	upper := *plan
	upper.Actions = append([]updateAction{}, plan.Actions...)
	for i := range upper.Actions {
		if upper.Actions[i].Kind == "MKDIR" {
			max := decimalText(^uint64(0))
			upper.Actions[i].Dir = &diskRoot{Device: max, Inode: max, Mount: max}
		}
	}
	in := updateIntent{Version: 1, Restore: restore, Workspace: s.Workspace, Root: s.Root, Old: *s.Base, Target: *ref, Plan: upper,
		Retired: updateRetired(s), OldCarry: s.Carry, OldRule: s.DeferredRule}
	bound, err := json.Marshal(in)
	if err != nil || len(bound) > history.MaxAssetBytes {
		return history.ErrLimit
	}
	if err := checkTransitionProjection(in, base, target); err != nil {
		return err
	}
	nodes, err := updateExpected(in, 0)
	if err != nil {
		return err
	}
	if err := verifyUpdateTree(ctx, live, nodes); err != nil {
		return err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return err
	}
	if err := reclaimReadyRecordTemps(ctx, d, s); err != nil {
		return err
	}
	budget := storagePlan{dirs: 2}
	budget.tree(target)
	budget.file(history.MaxAssetBytes)
	budget.file(history.MaxAssetBytes)
	budget.file(history.MaxAssetBytes)
	for _, action := range plan.Actions {
		if action.Kind == "MKDIR" {
			budget.dirs++
		}
	}
	// Disk reservation includes all target bytes as an upper bound
	// for live replacements; the existing live tree is not quota usage.
	var liveBudget storagePlan
	liveBudget.tree(target)
	if err := preflightProtected(ctx, d, budget, liveBudget); err != nil {
		return err
	}
	stage, err := mkdirGeneration(d.root, transitionDirectory(restore))
	if err != nil {
		return err
	}
	defer stage.Close()
	if !restore {
		if _, err = stageUpdateTarget(ctx, d, s, ref, manifest, target); err != nil {
			return err
		}
	}
	// Stage directory identities in protected storage before publishing
	// any plan. Crash replay can prove the exact no-replace rename.
	for i := range plan.Actions {
		a := &plan.Actions[i]
		if a.Kind != "MKDIR" {
			continue
		}
		dir, err := mkdirGeneration(stage, "dir-"+decimalText(uint64(i)))
		if err != nil {
			return err
		}
		id := rootRecord(dir.id)
		err = syncDir(dir)
		dir.Close()
		if err != nil {
			return err
		}
		a.Dir = &id
	}
	in.Plan = *plan
	if err := checkTransitionProjection(in, base, target); err != nil {
		return err
	}
	nodes, err = updateExpected(in, 0)
	if err != nil {
		return err
	}
	if err := verifyUpdateTree(ctx, live, nodes); err != nil {
		return err
	}
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > history.MaxAssetBytes {
		return history.ErrLimit
	}
	intentName := "intent"
	if restore {
		intentName = restoreIntentDraft
	}
	if err := newGenerationFile(stage, intentName, raw); err != nil {
		return err
	}
	if restore {
		if err := unix.Renameat2(stage.fd, intentName, stage.fd, "intent", unix.RENAME_NOREPLACE); err != nil {
			return err
		}
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	if err := syncDir(d.root); err != nil {
		return err
	}
	s.Phase = "MATERIALIZING"
	s.Restoring = restore
	s.Package, s.Rejected = nil, nil
	s.Transition = &artifactRef{ref.Generation.ID, digestText(raw)}
	cursor := "0"
	s.UpdateCursor = &cursor
	payload, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(payload)
}

func loadUpdate(ctx context.Context, d *RecordDir, live *Root) (stateRecord, *Root, updateIntent, map[string]store.File, error) {
	var zero stateRecord
	var in updateIntent
	fail := func(err error) (stateRecord, *Root, updateIntent, map[string]store.File, error) {
		return zero, nil, updateIntent{}, nil, err
	}
	selected, err := d.ReadRecord()
	if err != nil {
		return fail(err)
	}
	s, err := decodeState(selected)
	if err != nil || s.Phase != "MATERIALIZING" || s.Base == nil || s.Transition == nil ||
		s.UpdateCursor == nil || !s.matchesLive(live) {
		return fail(ErrUnsafe)
	}
	stage, err := openChild(d.root, transitionDirectory(s.Restoring))
	if err != nil {
		return fail(err)
	}
	bad := func(err error) (stateRecord, *Root, updateIntent, map[string]store.File, error) {
		stage.Close()
		return fail(err)
	}
	raw, err := stage.ReadFile("intent", history.MaxAssetBytes)
	if err != nil || digestText(raw) != s.Transition.Digest {
		return bad(ErrUnsafe)
	}
	if err := decodeStrictJSON(raw, &in); err != nil {
		return bad(err)
	}
	canonical, err := json.Marshal(in)
	if err != nil || !bytes.Equal(canonical, raw) || in.Version != 1 || in.Restore != s.Restoring ||
		in.Workspace != s.Workspace || in.Root != s.Root || !sameUpdateJSON(in.Old, *s.Base) ||
		!in.Target.valid() || in.Target.Generation.ID != s.Transition.ID || !in.Retired.valid() ||
		!sameJSON(in.OldCarry, s.Carry) || !sameJSON(in.OldRule, s.DeferredRule) {
		return bad(ErrUnsafe)
	}
	base, err := syncTarget(ctx, d, s, in.Old)
	if err != nil {
		return bad(err)
	}
	target, err := syncTarget(ctx, d, s, in.Target)
	if err != nil {
		return bad(err)
	}
	if err := verifyUpdateRetired(ctx, d, s, in.Retired, base); err != nil {
		return bad(err)
	}
	if err := checkTransitionProjection(in, base, target); err != nil {
		return bad(err)
	}
	if err := syncFileBytes(stage, "intent", raw); err != nil {
		return bad(err)
	}
	if err := syncDir(stage); err != nil {
		return bad(err)
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return bad(err)
	}
	return s, stage, in, target, nil
}

func absentUpdatePath(r *Root, path string) error {
	fd, err := r.open(path, unix.O_PATH|unix.O_NOFOLLOW)
	if err == nil {
		unix.Close(fd)
		return ErrUnsafe
	}
	if !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// Each action verifies its exact parent and precondition. A created
// directory can only be the original protected staged inode.
func applyUpdateAction(live, stage *Root, nodes map[string]updateNode, a updateAction, i int, target map[string]store.File, post bool) error {
	parentPath := filepath.Dir(a.Path)
	parent, err := openChild(live, parentPath)
	if err != nil {
		return err
	}
	defer parent.Close()
	if parentPath != "." {
		n, ok := nodes[parentPath]
		if !ok || n.Dir == nil || rootRecord(parent.id) != *n.Dir {
			return ErrUnsafe
		}
	}
	name := filepath.Base(a.Path)
	temp := "install-" + decimalText(uint64(i))
	dirTemp := "dir-" + decimalText(uint64(i))
	if post {
		switch a.Kind {
		case "DELETE", "RMDIR":
			if err := absentUpdatePath(parent, name); err != nil {
				return err
			}
		case "MKDIR":
			if err := absentUpdatePath(stage, dirTemp); err != nil {
				return err
			}
		case "INSTALL":
			if err := absentUpdatePath(stage, temp); err != nil {
				return err
			}
		}
	} else {
		if before, exists := nodes[a.Path]; exists {
			if err := verifyUpdateNode(live, before); err != nil {
				return err
			}
		} else if err := absentUpdatePath(parent, name); err != nil {
			return err
		}
		switch a.Kind {
		case "DELETE":
			if err := unix.Unlinkat(parent.fd, name, 0); err != nil {
				return err
			}
		case "RMDIR":
			dir, err := openChild(parent, name)
			if err != nil {
				return err
			}
			_, err = dir.List(".", 0)
			dir.Close()
			if err != nil {
				return err
			}
			if err := unix.Unlinkat(parent.fd, name, unix.AT_REMOVEDIR); err != nil {
				return err
			}
		case "MKDIR":
			dir, err := openChild(stage, dirTemp)
			if err != nil {
				return err
			}
			if a.Dir == nil || rootRecord(dir.id) != *a.Dir {
				dir.Close()
				return ErrUnsafe
			}
			_, err = dir.List(".", 0)
			dir.Close()
			if err != nil {
				return err
			}
			if err := unix.Renameat2(stage.fd, dirTemp, parent.fd, name, unix.RENAME_NOREPLACE); err != nil {
				return err
			}
		case "INSTALL":
			f, ok := target[a.Path]
			if !ok || a.After == nil || f.Entry.Content != *a.After {
				return ErrUnsafe
			}
			flags := uint(unix.RENAME_NOREPLACE)
			if a.Before != nil {
				flags = 0
			}
			if err := installStagedFile(stage, parent, name, i, f.Bytes, flags); err != nil {
				return err
			}
		default:
			return ErrUnsafe
		}
	}
	if err := advanceUpdate(nodes, a); err != nil {
		return err
	}
	if n, ok := nodes[a.Path]; ok {
		if err := verifyUpdateNode(live, n); err != nil {
			return err
		}
	} else if err := absentUpdatePath(parent, name); err != nil {
		return err
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	return syncDir(parent)
}

// Resume a pinned local update without contacting the authority. On
// reopen, accept exactly the recorded prefix or one complete in-flight
// effect. Any other topology or content is a recovery block.
func resumeUpdate(ctx context.Context, d *RecordDir, live *Root, limit int) (bool, error) {
	return resumeTransition(ctx, d, live, limit, false)
}

func resumeTransition(ctx context.Context, d *RecordDir, live *Root, limit int, restore bool) (bool, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || limit < -1 {
		return false, ErrUnsafe
	}
	s, stage, in, target, err := loadUpdate(ctx, d, live)
	if err != nil {
		return false, err
	}
	defer stage.Close()
	if s.Restoring != restore {
		return false, ErrUnsafe
	}
	n, ok := parseDecimal(*s.UpdateCursor)
	if !ok || n > uint64(len(in.Plan.Actions)) {
		return false, ErrUnsafe
	}
	nodes, err := updateExpected(in, int(n))
	if err != nil {
		return false, err
	}
	post := false
	if err := verifyUpdateTree(ctx, live, nodes); err != nil {
		if n == uint64(len(in.Plan.Actions)) {
			return false, err
		}
		next, e := updateExpected(in, int(n)+1)
		if e != nil || verifyUpdateTree(ctx, live, next) != nil {
			return false, ErrUnsafe
		}
		post = true
	}
	for i := int(n); i < len(in.Plan.Actions); i++ {
		if limit == 0 {
			return false, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := applyUpdateAction(live, stage, nodes, in.Plan.Actions[i], i, target, post); err != nil {
			return false, err
		}
		post = false
		cursor := decimalText(uint64(i + 1))
		s.UpdateCursor = &cursor
		raw, err := encodeState(s)
		if err != nil {
			return false, err
		}
		if err := d.ReplaceRecord(raw); err != nil {
			return false, err
		}
		if limit > 0 {
			limit--
		}
	}
	if err := verifyUpdateTree(ctx, live, nodes); err != nil {
		return false, err
	}
	carry, deferred := in.Plan.Carry, []byte(nil)
	if restore {
		carry, deferred = s.Carry, deferredBytes(s)
	}
	scan, err := live.Scan(ctx, target, carry, deferred)
	if err != nil || len(scan.Changes) != len(in.Plan.Visible) {
		return false, ErrUnsafe
	}
	for i, c := range scan.Changes {
		v := in.Plan.Visible[i]
		if c.Operation != 1 || c.Path != v.Path || history.CheckContent(v.Content, scan.Files[c.Path]) != nil {
			return false, ErrUnsafe
		}
	}
	names, err := stage.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != "intent" {
		return false, ErrUnsafe
	}
	s.Phase = "READY"
	s.Base = &in.Target
	if restore {
		s.Cleanup = &updateCleanup{Kind: "restore", Journal: *s.Transition, Retired: in.Retired}
	} else {
		s.Carry = in.Plan.Carry
		s.Deferred, s.DeferredRule = nil, nil
		s.Cleanup = &updateCleanup{Kind: "update", Journal: *s.Transition, Old: &in.Old, Retired: in.Retired}
	}
	s.Restoring = false
	s.Transition, s.UpdateCursor = nil, nil
	raw, err := encodeState(s)
	if err != nil {
		return false, err
	}
	if err := d.ReplaceRecord(raw); err != nil {
		return false, err
	}
	if err := finishUpdateCleanup(ctx, d, s); err != nil {
		return false, err
	}
	return true, nil
}
