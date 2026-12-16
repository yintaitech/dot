//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"sort"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

// FrozenPackage is an internal asset-only observation. It is not a
// submission or approval. Final metadata and input_digest do not exist yet.
type frozenPackage struct {
	Version     int            `json:"version"`
	Binding     int            `json:"binding_version"`
	Workspace   string         `json:"workspace_uuid"`
	Repository  string         `json:"repository"`
	Strand      string         `json:"strand"`
	Owner       string         `json:"owner"`
	Request     string         `json:"request"`
	Authority   string         `json:"authority_binding"`
	Profile     string         `json:"profile_hint"`
	Base        baseRef        `json:"base"`
	Asset       string         `json:"asset_digest"`
	Candidate   []manifestItem `json:"candidate"`
	CarryBefore []string       `json:"carry_before"`
	Expansion   []string       `json:"expansion"`
}

type frozenView struct {
	Package       frozenPackage
	BasePath      string
	CandidatePath string
	Changes       []ScanChange
	Descriptor    []byte
}

func contentBytes(c history.Content) []byte {
	return binding.Join(c.Digest[:], binding.U64(c.Length))
}

func ruleBytes(files map[string]store.File) []byte {
	f, ok := files[".dotignore"]
	if !ok {
		return []byte{0}
	}
	return binding.Join([]byte{1}, binding.U64(f.Entry.Content.Length), f.Entry.Content.Digest[:])
}

func candidateFromScan(base map[string]store.File, scan *ScanResult) map[string]store.File {
	out := make(map[string]store.File, len(scan.Files))
	for p, b := range scan.Files {
		e := base[p].Entry
		e.Content = history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
		out[p] = store.File{Entry: e, Bytes: b}
	}
	return out
}

// deriveAsset independently reconstructs sorted net changes and exact
// DD-02 V2 asset-side A. ADD has no new IDs; MODIFY carries only old IDs.
func deriveAsset(s stateRecord, request history.UUID, base, candidate map[string]store.File) ([]byte, []ScanChange, error) {
	if s.Base == nil || !s.valid() || !validUUID(uuidText(request)) || base == nil || candidate == nil {
		return nil, nil, history.ErrIntegrity
	}
	scope := history.Scope{}
	scope.Repository, _ = history.ParseUUID(s.Repository)
	scope.Strand, _ = history.ParseUUID(s.Strand)
	owner, _ := history.ParseUUID(s.Principal)
	pin, _ := history.ParseUUID(s.Base.Revision)
	seq, _ := parseDecimal(s.Base.Sequence)
	bm := make(map[string]history.Entry, len(base))
	cm := make(map[string]history.Entry, len(candidate))
	paths := map[string]bool{}
	for p, f := range base {
		if err := history.CheckContent(f.Entry.Content, f.Bytes); err != nil {
			return nil, nil, err
		}
		bm[p] = f.Entry
		paths[p] = true
	}
	for p, f := range candidate {
		if err := history.CheckContent(f.Entry.Content, f.Bytes); err != nil {
			return nil, nil, err
		}
		old := base[p].Entry
		if f.Entry.Asset != old.Asset || f.Entry.Version != old.Version {
			return nil, nil, history.ErrIntegrity
		}
		cm[p] = f.Entry
		paths[p] = true
	}
	d, err := history.BaseDigest(scope, pin, seq, bm)
	if err != nil || hex.EncodeToString(d[:]) != s.Base.ManifestDigest {
		return nil, nil, history.ErrIntegrity
	}
	if err := history.ValidateManifest(cm); err != nil {
		return nil, nil, err
	}
	if _, err := store.ParseIgnore(base[".dotignore"].Bytes); err != nil {
		return nil, nil, err
	}
	rules, err := store.ParseIgnore(candidate[".dotignore"].Bytes)
	if err != nil {
		return nil, nil, err
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	changes := []ScanChange{}
	var records []byte
	var size uint64
	for _, p := range ordered {
		old, before := base[p]
		newFile, after := candidate[p]
		var op byte
		switch {
		case before && after && bytes.Equal(old.Bytes, newFile.Bytes):
			continue
		case before && after:
			if old.Entry.Content == newFile.Entry.Content {
				return nil, nil, history.ErrIntegrity
			}
			op = 2
		case before:
			op = 3
		default:
			if rules.ExcludesLeaf(p) {
				return nil, nil, history.ErrIntegrity
			}
			op = 1
		}
		if len(changes) >= history.MaxChanges {
			return nil, nil, history.ErrLimit
		}
		changes = append(changes, ScanChange{p, op})
		records = append(records, binding.LengthBytes([]byte(p))...)
		records = append(records, op)
		if before {
			records = append(records, binding.Join(old.Entry.Asset[:], old.Entry.Version[:], contentBytes(old.Entry.Content))...)
		}
		if after {
			size += newFile.Entry.Content.Length
			if size > history.MaxChangeBytes {
				return nil, nil, history.ErrLimit
			}
			records = append(records, contentBytes(newFile.Entry.Content)...)
		}
	}
	a := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), scope.Repository[:], scope.Strand[:],
		owner[:], request[:], pin[:], binding.U64(seq), d[:], ruleBytes(base), ruleBytes(candidate),
		binding.U64(uint64(len(changes))), records)
	return a, changes, nil
}

func frozenItems(files map[string]store.File) []manifestItem {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]manifestItem, 0, len(paths))
	for _, p := range paths {
		f := files[p]
		item := manifestItem{Path: p, Length: decimalText(f.Entry.Content.Length), Digest: hex.EncodeToString(f.Entry.Content.Digest[:])}
		if f.Entry.Asset != (history.UUID{}) {
			item.Asset, item.Version = uuidText(f.Entry.Asset), uuidText(f.Entry.Version)
		}
		out = append(out, item)
	}
	return out
}

func computeExpansion(base map[string]store.File, changes []ScanChange, carry []string, deferred ...[]byte) ([]string, []string, error) {
	old, err := store.ParseIgnore(base[".dotignore"].Bytes)
	if err != nil {
		return nil, nil, err
	}
	var rule []byte
	if len(deferred) > 1 {
		return nil, nil, history.ErrIntegrity
	}
	if len(deferred) == 1 {
		rule = deferred[0]
	}
	q, err := store.ParseIgnore(rule)
	if err != nil {
		return nil, nil, err
	}
	e := map[string]bool{}
	for i, p := range carry {
		if history.ValidatePath(p) != nil || p == ".dotignore" || (i > 0 && carry[i-1] >= p) {
			return nil, nil, history.ErrIntegrity
		}
		if _, tracked := base[p]; tracked {
			return nil, nil, history.ErrIntegrity
		}
		e[p] = true
	}
	w := []string{}
	for _, c := range changes {
		if c.Operation == 1 && c.Path != ".dotignore" && (e[c.Path] || old.ExcludesLeaf(c.Path) || q.ExcludesLeaf(c.Path)) {
			w = append(w, c.Path)
			e[c.Path] = true
		}
	}
	if len(e) > history.MaxLiveAssets {
		return nil, nil, history.ErrLimit
	}
	next := make([]string, 0, len(e))
	for p := range e {
		next = append(next, p)
	}
	sort.Strings(next)
	return w, next, nil
}

func sameJSON(a, b any) bool {
	x, e := json.Marshal(a)
	y, f := json.Marshal(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

// readFrozenTree verifies full coverage, path types, exact lengths and
// hashes. A protected view cannot contain extra files or directories.
// sync=true re-establishes durability of every reachable file/directory.
func readFrozenTree(ctx context.Context, root *Root, items []manifestItem, sync bool) (map[string]store.File, error) {
	if items == nil || len(items) > history.MaxLiveAssets {
		return nil, history.ErrIntegrity
	}
	entries := make(map[string]history.Entry, len(items))
	parents := map[string]bool{}
	for i, item := range items {
		if history.ValidatePath(item.Path) != nil || (i > 0 && items[i-1].Path >= item.Path) || !validDigest(item.Digest) {
			return nil, history.ErrIntegrity
		}
		n, ok := parseDecimal(item.Length)
		if !ok || n > history.MaxAssetBytes {
			return nil, history.ErrIntegrity
		}
		e := history.Entry{Content: history.Content{Length: n}}
		if item.Asset != "" || item.Version != "" {
			if !validUUID(item.Asset) || !validUUID(item.Version) {
				return nil, history.ErrIntegrity
			}
			e.Asset, _ = history.ParseUUID(item.Asset)
			e.Version, _ = history.ParseUUID(item.Version)
		}
		h, _ := hex.DecodeString(item.Digest)
		copy(e.Content.Digest[:], h)
		entries[item.Path] = e
		for p := filepath.Dir(item.Path); p != "."; p = filepath.Dir(p) {
			parents[p] = true
		}
	}
	if err := history.ValidateManifest(entries); err != nil {
		return nil, err
	}
	files := make(map[string]store.File, len(items))
	count := 0
	var walk func(string) error
	walk = func(parent string) error {
		names, err := root.List(parent, history.MaxEntries-count)
		if err != nil {
			return err
		}
		count += len(names)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := name
			if parent != "." {
				p = parent + "/" + name
			}
			if parents[p] {
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			e, ok := entries[p]
			if !ok {
				return history.ErrIntegrity
			}
			data, err := root.ReadFile(p, e.Content.Length)
			if err != nil || history.CheckContent(e.Content, data) != nil {
				return history.ErrIntegrity
			}
			if sync {
				if err := freezeSyncFile(root, p, data); err != nil {
					return err
				}
			}
			files[p] = store.File{Entry: e, Bytes: data}
		}
		if sync {
			dir, err := openChild(root, parent)
			if err != nil {
				return err
			}
			defer dir.Close()
			return syncDir(dir)
		}
		return nil
	}
	if err := walk("."); err != nil {
		return nil, err
	}
	if len(files) != len(entries) {
		return nil, history.ErrIntegrity
	}
	return files, nil
}

func freezeSyncFile(root *Root, p string, data []byte) error {
	return syncFileBytes(root, p, data)
}

func readFrozen(ctx context.Context, d *RecordDir, s stateRecord, base map[string]store.File, sync bool) (*frozenView, error) {
	if s.Package == nil || s.Base == nil {
		return nil, ErrUnsafe
	}
	p, err := openChild(d.root, "packages/"+s.Package.ID)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	names, err := p.List(".", 4)
	if err != nil || !sameJSON(names, []string{"base", "candidate", "descriptor", "manifest"}) {
		return nil, ErrUnsafe
	}
	raw, err := p.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(raw) != s.Package.Digest {
		return nil, history.ErrIntegrity
	}
	var m frozenPackage
	if err := decodeStrictJSON(raw, &m); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(raw, canonical) || m.Version != 1 || m.Binding != 2 ||
		m.Workspace != s.Workspace || m.Repository != s.Repository || m.Strand != s.Strand ||
		m.Owner != s.Principal || m.Request != s.Package.ID || m.Authority != s.Authority ||
		m.Profile != s.Profile || !sameJSON(m.Base, *s.Base) || m.CarryBefore == nil || m.Expansion == nil {
		return nil, history.ErrIntegrity
	}
	br, err := openChild(p, "base")
	if err != nil {
		return nil, err
	}
	defer br.Close()
	cr, err := openChild(p, "candidate")
	if err != nil {
		return nil, err
	}
	defer cr.Close()
	b, err := readFrozenTree(ctx, br, frozenItems(base), sync)
	if err != nil {
		return nil, err
	}
	for path, f := range base {
		got := b[path]
		if got.Entry != f.Entry || !bytes.Equal(got.Bytes, f.Bytes) {
			return nil, history.ErrIntegrity
		}
	}
	c, err := readFrozenTree(ctx, cr, m.Candidate, sync)
	if err != nil {
		return nil, err
	}
	request, _ := history.ParseUUID(m.Request)
	a, changes, err := deriveAsset(s, request, b, c)
	if err != nil || digestText(a) != m.Asset {
		return nil, history.ErrIntegrity
	}
	w, next, err := computeExpansion(b, changes, m.CarryBefore, deferredBytes(s))
	if err != nil || !sameJSON(w, m.Expansion) || !sameJSON(next, s.Carry) {
		return nil, history.ErrIntegrity
	}
	actual, err := p.ReadFile("descriptor", history.MaxAssetBytes)
	if err != nil || !bytes.Equal(actual, a) {
		return nil, history.ErrIntegrity
	}
	if sync {
		for name, data := range map[string][]byte{"manifest": raw, "descriptor": a} {
			if err := freezeSyncFile(p, name, data); err != nil {
				return nil, err
			}
		}
		if err := syncDir(p); err != nil {
			return nil, err
		}
	}
	return &frozenView{Package: m, BasePath: br.path, CandidatePath: cr.path, Changes: changes, Descriptor: a}, nil
}

// localFreeze performs the protected asset-only publication. The registry
// coordinator must verify and sync registration and anchors first, and
// keep the editor quiesced. Deferred/rejected/terminal artifacts are
// deliberately blocked until their recovery coordinators are integrated.
func localFreeze(ctx context.Context, d *RecordDir, live *Root, registeredWorkspace string) (*frozenView, error) {
	return localFreezeChecked(ctx, d, live, registeredWorkspace, nil)
}

func localFreezeChecked(ctx context.Context, d *RecordDir, live *Root, registeredWorkspace string, validate func(bool) error) (*frozenView, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || !disjoint(d.root.path, live.path) ||
		d.root.id.Device != live.id.Device || d.root.id.Mount != live.id.Mount {
		return nil, ErrUnsafe
	}
	raw, err := d.ReadRecord()
	if err != nil {
		return nil, err
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Workspace != registeredWorkspace ||
		!s.matchesLive(live) || s.CommitCleanup ||
		s.Disposition != nil || s.Cleanup != nil {
		return nil, ErrUnsafe
	}
	if err := guardRestoreStage(d); err != nil {
		return nil, err
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return nil, err
	}
	if s.RetiredPackage == nil {
		// A complete, unpublished Freeze package is never an approval.
		// Retire it durably before starting a deliberately new Freeze.
		if err := retireUnpublishedFreeze(ctx, d, s, base); err != nil {
			return nil, err
		}
		raw, err = d.ReadRecord()
		if err != nil {
			return nil, err
		}
		s, err = decodeState(raw)
		if err != nil {
			return nil, err
		}
	}
	if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return nil, err
	}
	if s.RetiredPackage != nil {
		if err := finishFrozenCleanup(ctx, d, s, base); err != nil {
			return nil, err
		}
		raw, err = d.ReadRecord()
		if err != nil {
			return nil, err
		}
		s, err = decodeState(raw)
		if err != nil {
			return nil, err
		}
	}
	if err := reclaimReadyRecordTemps(ctx, d, s); err != nil {
		return nil, err
	}
	// Sync the complete referenced base before state advance.
	g, err := openChild(d.root, "generations/"+s.Base.Generation.ID)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	b, err := openChild(g, "files")
	if err != nil {
		return nil, err
	}
	defer b.Close()
	if _, err := readFrozenTree(ctx, b, frozenItems(base), true); err != nil {
		return nil, err
	}
	mraw, err := g.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(mraw) != s.Base.Generation.Digest {
		return nil, history.ErrIntegrity
	}
	if err := freezeSyncFile(g, "manifest", mraw); err != nil {
		return nil, err
	}
	if err := syncDir(g); err != nil {
		return nil, err
	}
	gp, err := openChild(d.root, "generations")
	if err != nil {
		return nil, err
	}
	defer gp.Close()
	if err := syncDir(gp); err != nil {
		return nil, err
	}
	// The registry owns this private directory. Creation is safe only
	// before the first package; a missing referenced package is corruption.
	packages, err := optionalChild(d.root, "packages")
	if err != nil {
		return nil, err
	}
	if packages == nil {
		if s.Package != nil || s.Rejected != nil {
			return nil, ErrUnsafe
		}
		packages, err = mkdirGeneration(d.root, "packages")
		if err != nil {
			return nil, err
		}
		if err := syncDir(d.root); err != nil {
			packages.Close()
			return nil, err
		}
	}
	defer packages.Close()
	previous := s.Package
	if previous == nil {
		previous = s.Rejected
	}
	names, err := packages.List(".", 1)
	if err != nil || (previous == nil && len(names) != 0) ||
		(previous != nil && (len(names) != 1 || names[0] != previous.ID)) {
		return nil, ErrUnsafe
	}
	if previous != nil {
		check := s
		check.Package, check.Rejected = previous, nil
		if _, err := readFrozen(ctx, d, check, base, true); err != nil {
			return nil, err
		}
	}
	if err := syncDir(packages); err != nil {
		return nil, err
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return nil, err
	}
	scan, err := live.scanForImport(ctx, base, s.Carry, deferredBytes(s))
	if err != nil {
		return nil, err
	}
	if validate != nil {
		if err := validate(len(scan.Changes) != 0); err != nil {
			return nil, err
		}
	}
	candidate := candidateFromScan(base, scan)
	request, err := history.AllocateUUID()
	if err != nil {
		return nil, err
	}
	a, changes, err := deriveAsset(s, request, base, candidate)
	if err != nil {
		return nil, err
	}
	w, carry, err := computeExpansion(base, changes, s.Carry, deferredBytes(s))
	if err != nil || !sameJSON(w, append([]string{}, scan.Expansion...)) {
		return nil, history.ErrIntegrity
	}
	m := frozenPackage{
		Version: 1, Binding: 2, Workspace: s.Workspace, Repository: s.Repository,
		Strand: s.Strand, Owner: s.Principal, Request: uuidText(request), Authority: s.Authority,
		Profile: s.Profile, Base: *s.Base, Asset: digestText(a), Candidate: frozenItems(candidate),
		CarryBefore: append([]string{}, s.Carry...), Expansion: w,
	}
	payload, err := json.Marshal(m)
	if err != nil || len(payload) > history.MaxAssetBytes {
		return nil, history.ErrLimit
	}
	plan := storagePlan{dirs: 1}
	plan.tree(base)
	plan.tree(candidate)
	plan.file(uint64(len(a)))
	plan.file(uint64(len(payload)))
	if err := preflightProtected(ctx, d, plan, storagePlan{}); err != nil {
		return nil, err
	}
	p, err := mkdirGeneration(packages, m.Request)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	for _, item := range []struct {
		name  string
		files map[string]store.File
	}{{"base", base}, {"candidate", candidate}} {
		tree, err := mkdirGeneration(p, item.name)
		if err != nil {
			return nil, err
		}
		err = writeGenerationTree(ctx, tree, item.files)
		tree.Close()
		if err != nil {
			return nil, err
		}
	}
	if err := newGenerationFile(p, "descriptor", a); err != nil {
		return nil, err
	}
	if err := newGenerationFile(p, "manifest", payload); err != nil {
		return nil, err
	}
	if err := syncDir(p); err != nil {
		return nil, err
	}
	if err := syncDir(packages); err != nil {
		return nil, err
	}
	s.RetiredPackage = previous
	s.Rejected = nil
	s.Package = &artifactRef{m.Request, digestText(payload)}
	s.Carry = carry
	view, err := readFrozen(ctx, d, s, base, true)
	if err != nil {
		return nil, err
	}
	if err := live.Check(); err != nil {
		return nil, err
	}
	next, err := encodeState(s)
	if err != nil {
		return nil, err
	}
	current, err := d.ReadRecord()
	if err != nil || !bytes.Equal(current, raw) {
		return nil, ErrUnsafe
	}
	if err := d.ReplaceRecord(next); err != nil {
		return nil, err
	}
	if err := finishFrozenCleanup(ctx, d, s, base); err != nil {
		return nil, err
	}
	return view, nil
}
