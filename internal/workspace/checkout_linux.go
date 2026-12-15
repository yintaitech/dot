//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

// Initial checkout recovery is deliberately separate from target selection.
// A resumed checkout never requests a new pin or reconstructs target bytes
// from the live directory.
type checkoutIntent struct {
	Version   int      `json:"version"`
	Workspace string   `json:"workspace_uuid"`
	Root      diskRoot `json:"root"`
	Target    baseRef  `json:"target"`
}

type checkoutAction struct {
	Path string
	Dir  bool
}

func checkoutActions(files map[string]store.File) []checkoutAction {
	dirs := map[string]bool{}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
	}
	parents := make([]string, 0, len(dirs))
	for p := range dirs {
		parents = append(parents, p)
	}
	sort.Strings(parents)
	sort.Strings(paths)
	out := make([]checkoutAction, 0, len(parents)+len(paths))
	for _, p := range parents {
		out = append(out, checkoutAction{p, true})
	}
	for _, p := range paths {
		out = append(out, checkoutAction{p, false})
	}
	return out
}

// syncFileBytes rechecks a pinned ordinary file and its path before and
// after fsync. The protected host must exclude concurrent editors.
func syncFileBytes(r *Root, path string, expected []byte) error {
	fd, err := r.open(path, unix.O_PATH)
	if err != nil {
		return err
	}
	st, err := stat(fd)
	unix.Close(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size != int64(len(expected)) {
		return ErrUnsafe
	}
	rd, err := r.open(path, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(rd), path)
	defer f.Close()
	opened, err := stat(rd)
	if err != nil || !stable(st, opened) {
		return ErrUnsafe
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if err != nil || !bytes.Equal(raw, expected) {
		return ErrUnsafe
	}
	if err := r.checkPath(path, st); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return r.checkPath(path, st)
}

func syncTarget(ctx context.Context, d *RecordDir, s stateRecord, ref baseRef) (map[string]store.File, error) {
	s.Base = &ref
	files, err := readBase(ctx, d, s)
	if err != nil {
		return nil, err
	}
	g, err := openChild(d.root, "generations/"+ref.Generation.ID)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	raw, err := g.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(raw) != ref.Generation.Digest {
		return nil, ErrUnsafe
	}
	if err := syncFileBytes(g, "manifest", raw); err != nil {
		return nil, err
	}
	root, err := openChild(g, "files")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	actions := checkoutActions(files)
	for i := len(actions) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a := actions[i]
		if a.Dir {
			dir, err := openChild(root, a.Path)
			if err != nil {
				return nil, err
			}
			err = syncDir(dir)
			dir.Close()
			if err != nil {
				return nil, err
			}
		} else if err := syncFileBytes(root, a.Path, files[a.Path].Bytes); err != nil {
			return nil, err
		}
	}
	if err := syncDir(root); err != nil {
		return nil, err
	}
	if err := syncDir(g); err != nil {
		return nil, err
	}
	parent, err := openChild(d.root, "generations")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := syncDir(parent); err != nil {
		return nil, err
	}
	if err := syncDir(d.root); err != nil {
		return nil, err
	}
	return readBase(ctx, d, s)
}

// Lock registry first, verify association and re-establish its durability,
// then acquire the existing workspace lock. The registry lock is released
// before materialization; a completed slot association is immutable.
func openInitialCheckout(regPath string, regID RootIdentity, live *Root) (*RecordDir, error) {
	reg, err := LockRecords(regPath, regID, true)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	if !disjoint(reg.root.path, live.path) || reg.root.id.Device != live.id.Device || reg.root.id.Mount != live.id.Mount {
		return nil, ErrUnsafe
	}
	s, raw, err := loadRegistry(reg)
	if err != nil {
		return nil, err
	}
	slots, err := registrySlots(reg, s)
	if err != nil {
		return nil, err
	}
	defer slots.Close()
	for _, e := range s.Entries {
		if e.RootPath != live.path {
			continue
		}
		if e.Root != rootRecord(live.id) {
			return nil, ErrUnsafe
		}
		slot, err := openChild(slots, e.Workspace)
		if err != nil {
			return nil, err
		}
		defer slot.Close()
		if rootRecord(slot.id) != *e.Slot {
			return nil, ErrUnsafe
		}
		d, err := LockRecords(slot.path, slot.id, true)
		if err != nil {
			return nil, err
		}
		fail := func(err error) (*RecordDir, error) {
			d.Close()
			return nil, err
		}
		payload, err := d.ReadRecord()
		if err != nil {
			return fail(err)
		}
		state, err := decodeState(payload)
		if err != nil || state.Workspace != e.Workspace || state.RootPath != e.RootPath || state.Root != e.Root {
			return fail(ErrUnsafe)
		}
		if err := syncDir(slot); err != nil {
			return fail(err)
		}
		if err := syncDir(slots); err != nil {
			return fail(err)
		}
		if err := reg.syncSelectedRecord(raw); err != nil {
			return fail(err)
		}
		if err := d.syncSelectedRecord(payload); err != nil {
			return fail(err)
		}
		return d, nil
	}
	return nil, ErrUnsafe
}

// beginInitialCheckout publishes one immutable intent after all protected
// bytes are durable. It never touches the live tree. Only existing
// registered empty roots are supported by this candidate.
func beginInitialCheckout(ctx context.Context, d *RecordDir, live *Root, pin history.UUID, seq uint64, expected binding.Digest, files map[string]store.File) error {
	raw, err := d.ReadRecord()
	if err != nil {
		return err
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "INITIALIZING" || s.RootPath != live.path || s.Root != rootRecord(live.id) {
		return ErrUnsafe
	}
	if _, err := live.List(".", 0); err != nil {
		return err
	}
	ref, err := stageInitialBase(ctx, d, raw, pin, seq, expected, files)
	if err != nil {
		return err
	}
	intent := checkoutIntent{Version: 1, Workspace: s.Workspace, Root: s.Root, Target: *ref}
	payload, err := json.Marshal(intent)
	if err != nil {
		return err
	}
	dir, err := mkdirGeneration(d.root, "checkout")
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := newGenerationFile(dir, "intent", payload); err != nil {
		return err
	}
	if err := createCheckoutLog(dir); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := syncDir(d.root); err != nil {
		return err
	}
	if _, err := live.List(".", 0); err != nil {
		return err
	}
	s.Phase = "MATERIALIZING"
	s.Transition = &artifactRef{ref.Generation.ID, digestText(payload)}
	seed := s.Transition.Digest
	s.Checkout = &checkoutProgress{Cursor: "0", Dirs: []diskRoot{}, Log: &seed}
	next, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(next)
}

func loadCheckout(ctx context.Context, d *RecordDir, live *Root) (stateRecord, *Root, baseRef, map[string]store.File, error) {
	var zero stateRecord
	var target baseRef
	fail := func(err error) (stateRecord, *Root, baseRef, map[string]store.File, error) {
		return zero, nil, target, nil, err
	}
	raw, err := d.ReadRecord()
	if err != nil {
		return fail(err)
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "MATERIALIZING" || s.Checkout == nil || s.Transition == nil ||
		s.Root != rootRecord(live.id) || s.RootPath != live.path {
		return fail(ErrUnsafe)
	}
	dir, err := openChild(d.root, "checkout")
	if err != nil {
		return fail(err)
	}
	closeFail := func(err error) (stateRecord, *Root, baseRef, map[string]store.File, error) {
		dir.Close()
		return fail(err)
	}
	payload, err := dir.ReadFile("intent", history.MaxAssetBytes)
	if err != nil || digestText(payload) != s.Transition.Digest {
		return closeFail(ErrUnsafe)
	}
	var intent checkoutIntent
	if err := decodeStrictJSON(payload, &intent); err != nil {
		return closeFail(err)
	}
	canonical, err := json.Marshal(intent)
	if err != nil || !bytes.Equal(canonical, payload) || intent.Version != 1 ||
		intent.Workspace != s.Workspace || intent.Root != s.Root || !intent.Target.valid() ||
		intent.Target.Generation.ID != s.Transition.ID {
		return closeFail(ErrUnsafe)
	}
	files, err := syncTarget(ctx, d, s, intent.Target)
	if err != nil {
		return closeFail(err)
	}
	if err := syncFileBytes(dir, "intent", payload); err != nil {
		return closeFail(err)
	}
	if err := syncDir(dir); err != nil {
		return closeFail(err)
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return closeFail(err)
	}
	return s, dir, intent.Target, files, nil
}

// Verify every still-relevant completed effect and the single possible
// in-flight effect. Initial checkout starts empty, so all other paths are
// unexpected, even if ignored by target rules. Completed directory inode
// identities are compared against the durable cursor evidence.
func verifyCheckoutPrefix(ctx context.Context, live *Root, actions []checkoutAction, files map[string]store.File, progress *checkoutProgress) (bool, error) {
	n, ok := parseDecimal(progress.Cursor)
	if !ok || n > uint64(len(actions)) {
		return false, ErrUnsafe
	}
	cursor := int(n)
	required := map[string]int{}
	for i := 0; i < cursor; i++ {
		required[actions[i].Path] = i
	}
	dirs := 0
	for i := 0; i < cursor && actions[i].Dir; i++ {
		dirs++
	}
	if dirs != len(progress.Dirs) {
		return false, ErrUnsafe
	}
	seen := map[string]bool{}
	post := false
	count := 0
	var walk func(string) error
	walk = func(parent string) error {
		names, err := live.List(parent, history.MaxEntries-count)
		if err != nil {
			return err
		}
		count += len(names)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			path := name
			if parent != "." {
				path = parent + "/" + name
			}
			i, present := required[path]
			if !present {
				if cursor == len(actions) || path != actions[cursor].Path || post {
					return ErrUnsafe
				}
				i = cursor
				post = true
			}
			seen[path] = true
			if actions[i].Dir {
				dir, err := openChild(live, path)
				if err != nil {
					return err
				}
				if i < cursor && rootRecord(dir.id) != progress.Dirs[i] {
					dir.Close()
					return ErrUnsafe
				}
				err = walk(path)
				if err == nil {
					err = syncDir(dir)
				}
				dir.Close()
				if err != nil {
					return err
				}
			} else if err := syncFileBytes(live, path, files[path].Bytes); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk("."); err != nil {
		return false, err
	}
	for p := range required {
		if !seen[p] {
			return false, ErrUnsafe
		}
	}
	if err := syncDir(live); err != nil {
		return false, err
	}
	return post, nil
}

// install uses deterministic protected staging names. A complete retained
// temp may be re-used after exact verification; damaged temps block recovery.
func installCheckoutFile(stage, parent *Root, name string, index int, data []byte) error {
	return installStagedFile(stage, parent, name, index, data, unix.RENAME_NOREPLACE)
}

func installStagedFile(stage, parent *Root, name string, index int, data []byte, flags uint) error {
	temp := "install-" + decimalText(uint64(index))
	fd, err := unix.Openat(stage.fd, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err == nil {
		f := os.NewFile(uintptr(fd), temp)
		n, writeErr := f.Write(data)
		if writeErr == nil && n != len(data) {
			writeErr = io.ErrShortWrite
		}
		if writeErr == nil {
			writeErr = f.Sync()
		}
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	} else if !errors.Is(err, unix.EEXIST) {
		return err
	}
	if err := syncFileBytes(stage, temp, data); err != nil {
		return err
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	if err := parent.Check(); err != nil {
		return err
	}
	if err := unix.Renameat2(stage.fd, temp, parent.fd, name, flags); err != nil {
		return err
	}
	if err := syncFileBytes(parent, name, data); err != nil {
		return err
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	return syncDir(parent)
}

// applyCheckoutAction may be called before cursor publication. Replay
// verifies either the exact precondition or already completed postcondition.
func applyCheckoutAction(live, stage *Root, a checkoutAction, index int, files map[string]store.File, post bool) (*diskRoot, error) {
	parent, err := openChild(live, filepath.Dir(a.Path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := filepath.Base(a.Path)
	if a.Dir {
		if !post {
			if err := unix.Mkdirat(parent.fd, name, 0700); err != nil {
				return nil, err
			}
		}
		dir, err := openChild(parent, name)
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		if _, err := dir.List(".", 0); err != nil {
			return nil, err
		}
		if err := syncDir(dir); err != nil {
			return nil, err
		}
		if err := syncDir(parent); err != nil {
			return nil, err
		}
		id := rootRecord(dir.id)
		return &id, nil
	}
	if !post {
		return nil, installCheckoutFile(stage, parent, name, index, files[a.Path].Bytes)
	}
	// A postcondition and leftover staged temp is ambiguous: preserve both.
	temp := "install-" + decimalText(uint64(index))
	fd, err := stage.open(temp, unix.O_PATH|unix.O_NOFOLLOW)
	if err == nil {
		unix.Close(fd)
		return nil, ErrUnsafe
	}
	if !errors.Is(err, unix.ENOENT) {
		return nil, err
	}
	if err := syncFileBytes(parent, name, files[a.Path].Bytes); err != nil {
		return nil, err
	}
	if err := syncDir(stage); err != nil {
		return nil, err
	}
	return nil, syncDir(parent)
}

// resumeInitialCheckout performs the complete local roll-forward. A bounded
// action count is a test seam for interruption; -1 executes all actions.
// It reports complete only after atomic READY publication.
func resumeInitialCheckout(ctx context.Context, d *RecordDir, live *Root, limit int) (bool, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || limit < -1 {
		return false, ErrUnsafe
	}
	s, stage, target, files, err := loadCheckout(ctx, d, live)
	if err != nil {
		return false, err
	}
	defer stage.Close()
	actions := checkoutActions(files)
	journal, progress, err := openCheckoutProgress(stage, s, actions)
	if err != nil {
		return false, err
	}
	defer journal.close()
	post, err := verifyCheckoutPrefix(ctx, live, actions, files, progress)
	if err != nil {
		return false, err
	}
	if journal != nil && len(journal.tail) != 0 && !post {
		return false, ErrUnsafe
	}
	n, _ := parseDecimal(s.Checkout.Cursor)
	for i := int(n); i < len(actions); i++ {
		if limit == 0 {
			return false, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		dir, err := applyCheckoutAction(live, stage, actions[i], i, files, post)
		if err != nil {
			return false, err
		}
		post = false
		if dir != nil {
			if journal != nil {
				if err := journal.appendDir(uint64(i), *dir); err != nil {
					return false, err
				}
				digest := journal.digest()
				s.Checkout.Log = &digest
			} else {
				s.Checkout.Dirs = append(s.Checkout.Dirs, *dir)
			}
			progress.Dirs = append(progress.Dirs, *dir)
		}
		s.Checkout.Cursor = decimalText(uint64(i + 1))
		progress.Cursor = s.Checkout.Cursor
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
	if _, err := verifyCheckoutPrefix(ctx, live, actions, files, progress); err != nil {
		return false, err
	}
	expected := []string{"intent"}
	if journal != nil {
		// Recheck the full selected on-disk chain once before READY, not
		// merely the in-memory identities. This remains linear overall.
		confirmed, _, err := openCheckoutLog(stage, s.Transition.Digest, journal.count, journal.digest(), false)
		if err != nil {
			return false, err
		}
		confirmed.close()
		expected = []string{checkoutLogName, "intent"}
	}
	names, err := stage.List(".", len(expected))
	if err != nil || !sameJSON(names, expected) {
		return false, ErrUnsafe
	}
	s.Phase = "READY"
	s.Base = &target
	s.Cleanup = &updateCleanup{Kind: "checkout", Journal: *s.Transition}
	if journal != nil {
		s.Cleanup.Progress = &checkoutLogRef{Count: decimalText(journal.count), Digest: journal.digest()}
	}
	s.Transition = nil
	s.Checkout = nil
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
