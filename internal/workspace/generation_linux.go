//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

// prepareBase checks a complete target against the caller's verified pin
// and manifest digest before any protected generation is created.
// Transport admission and successful END verification remain caller duties.
func prepareBase(s stateRecord, pin history.UUID, seq uint64, expected binding.Digest, files map[string]store.File) (*baseRef, []byte, error) {
	if !s.valid() || files == nil || !validUUID(uuidText(pin)) || (seq == 0 && len(files) != 0) {
		return nil, nil, history.ErrIntegrity
	}
	if len(files) > history.MaxLiveAssets {
		return nil, nil, history.ErrLimit
	}
	entries := make(map[string]history.Entry, len(files))
	paths := make([]string, 0, len(files))
	for p, f := range files {
		entries[p] = f.Entry
		paths = append(paths, p)
	}
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, seq, entries)
	if err != nil {
		return nil, nil, err
	}
	if digest != expected {
		return nil, nil, history.ErrIntegrity
	}
	sort.Strings(paths)
	m := baseManifest{
		Version: 1, Complete: true, Repository: s.Repository, Strand: s.Strand,
		Revision: uuidText(pin), Sequence: decimalText(seq), Items: make([]manifestItem, 0, len(paths)),
	}
	for _, p := range paths {
		f := files[p]
		if err := history.CheckContent(f.Entry.Content, f.Bytes); err != nil {
			return nil, nil, err
		}
		m.Items = append(m.Items, manifestItem{
			Path: p, Asset: uuidText(f.Entry.Asset), Version: uuidText(f.Entry.Version),
			Length: decimalText(f.Entry.Content.Length), Digest: hex.EncodeToString(f.Entry.Content.Digest[:]),
		})
	}
	if _, err := store.ParseIgnore(files[".dotignore"].Bytes); err != nil {
		return nil, nil, history.ErrIntegrity
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > history.MaxAssetBytes {
		return nil, nil, history.ErrLimit
	}
	id, err := history.AllocateUUID()
	if err != nil {
		return nil, nil, err
	}
	ref := &baseRef{
		Generation: artifactRef{uuidText(id), digestText(raw)}, Revision: m.Revision,
		Sequence: m.Sequence, Count: decimalText(uint64(len(paths))), ManifestDigest: hex.EncodeToString(digest[:]),
	}
	if rule, ok := entries[".dotignore"]; ok {
		ref.Rule = &contentRef{decimalText(rule.Content.Length), hex.EncodeToString(rule.Content.Digest[:])}
	}
	check := s
	check.Base = ref
	if _, err := verifyManifest(raw, check); err != nil {
		return nil, nil, err
	}
	return ref, raw, nil
}

// newGenerationFile creates a separate immutable byte copy; no live inode
// or preexisting file can be reused. The enclosing host isolates writers.
func newGenerationFile(parent *Root, name string, data []byte) error {
	return newGenerationStream(parent, name, func(w io.Writer) error {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		return nil
	})
}

func newGenerationStream(parent *Root, name string, write func(io.Writer) error) error {
	if filepath.Base(name) != name || parent.validateRelative(name) != nil {
		return ErrUnsafe
	}
	if err := parent.Check(); err != nil {
		return err
	}
	fd, err := unix.Openat(parent.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if err := write(f); err != nil {
		return err
	}
	if err := f.Chmod(0400); err != nil {
		return err
	}
	syncSpan := e4metrics.Start("workspace_file_fsync")
	err = f.Sync()
	syncSpan.Done()
	if err != nil {
		return err
	}
	st, err := stat(fd)
	if err != nil {
		return err
	}
	return parent.checkPath(name, st)
}

func mkdirGeneration(parent *Root, name string) (*Root, error) {
	if filepath.Base(name) != name || parent.validateRelative(name) != nil {
		return nil, ErrUnsafe
	}
	if err := parent.Check(); err != nil {
		return nil, err
	}
	if err := unix.Mkdirat(parent.fd, name, 0700); err != nil {
		return nil, err
	}
	return openChild(parent, name)
}

// writeGenerationTree materializes exact paths in a new protected tree.
// Parent directories are created once; fsync is bottom-up after children.
func writeGenerationTree(ctx context.Context, root *Root, files map[string]store.File) error {
	paths := make([]string, 0, len(files))
	dirs := map[string]bool{}
	for p := range files {
		if err := history.ValidatePath(p); err != nil {
			return err
		}
		paths = append(paths, p)
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
	}
	ordered := make([]string, 0, len(dirs))
	for dir := range dirs {
		ordered = append(ordered, dir)
	}
	sort.Strings(ordered)
	sort.Strings(paths)
	for _, dir := range ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := openChild(root, filepath.Dir(dir))
		if err != nil {
			return err
		}
		child, err := mkdirGeneration(p, filepath.Base(dir))
		p.Close()
		if err != nil {
			return err
		}
		child.Close()
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := openChild(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		err = newGenerationFile(p, filepath.Base(path), files[path].Bytes)
		p.Close()
		if err != nil {
			return err
		}
	}
	for i := len(ordered) - 1; i >= 0; i-- {
		dir, err := openChild(root, ordered[i])
		if err != nil {
			return err
		}
		err = syncDir(dir)
		dir.Close()
		if err != nil {
			return err
		}
	}
	return syncDir(root)
}

// stageInitialBase builds one durable target, but does not publish READY or
// mutate live files. Requires a verified registration association and
// selected-state durability barrier from the coordinator. Until transition
// recovery exists, any prior generation blocks instead of being discarded.
func stageInitialBase(ctx context.Context, d *RecordDir, selected []byte, pin history.UUID, seq uint64, expected binding.Digest, files map[string]store.File) (*baseRef, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain {
		return nil, ErrUnsafe
	}
	current, err := d.ReadRecord()
	if err != nil || !bytes.Equal(current, selected) {
		return nil, ErrUnsafe
	}
	s, err := decodeState(current)
	if err != nil || s.Phase != "INITIALIZING" {
		return nil, ErrUnsafe
	}
	ref, raw, err := prepareBase(s, pin, seq, expected, files)
	if err != nil {
		return nil, err
	}
	parent, err := openChild(d.root, "generations")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if _, err := parent.List(".", 0); err != nil {
		return nil, err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return nil, err
	}
	// Reserve the new immutable base, checkout intent, and the live
	// materialization before creating protected generation data.
	plan := storagePlan{dirs: 2}
	plan.tree(files)
	plan.file(uint64(len(raw)))
	plan.file(history.MaxAssetBytes)
	plan.file(history.MaxAssetBytes)
	// Bounded directory journal (including a possible in-flight record).
	plan.file(uint64(history.MaxEntries) * checkoutLogEntryBytes)
	var livePlan storagePlan
	livePlan.tree(files)
	if err := preflightProtected(ctx, d, plan, livePlan); err != nil {
		return nil, err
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
	if err := newGenerationFile(g, "manifest", raw); err != nil {
		return nil, err
	}
	if err := syncDir(g); err != nil {
		return nil, err
	}
	if err := syncDir(parent); err != nil {
		return nil, err
	}
	if err := syncDir(d.root); err != nil {
		return nil, err
	}
	s.Base = ref
	got, err := readBase(ctx, d, s)
	if err != nil || len(got) != len(files) {
		return nil, history.ErrIntegrity
	}
	for p, f := range files {
		v, ok := got[p]
		if !ok || v.Entry != f.Entry || !bytes.Equal(v.Bytes, f.Bytes) {
			return nil, history.ErrIntegrity
		}
	}
	current, err = d.ReadRecord()
	if err != nil || !bytes.Equal(current, selected) {
		return nil, ErrUnsafe
	}
	return ref, nil
}
