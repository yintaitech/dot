//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

var ErrNotRepository = errors.New("NOT_REPOSITORY")
var ErrUnmanaged = errors.New("UNMANAGED")
var ErrPublication = errors.New("CLONE_PUBLICATION_UNCERTAIN")
var ErrAddIncomplete = errors.New("ADD_INCOMPLETE")
var ErrNameConflict = errors.New("NAME_CONFLICT")

type LocalConfig struct {
	Version    int      `json:"version"`
	Instance   string   `json:"instance_id"`
	Repository string   `json:"repository_id"`
	Label      string   `json:"repository_name"`
	Principal  string   `json:"principal_id"`
	Authority  string   `json:"authority_binding"`
	Profile    string   `json:"profile"`
	Kind       string   `json:"kind"`
	Target     string   `json:"initial_target"`
	Root       diskRoot `json:"initial_root"`
}

func (c LocalConfig) valid() bool {
	_, _, validLabel := history.SplitRepositoryName(c.Label)
	return c.Version == 4 && validUUID(c.Instance) && validUUID(c.Repository) && validLabel && validUUID(c.Principal) && validBinding(c.Authority) && c.Profile != "" && (c.Kind == "clone" || c.Kind == "init") && validAbsolute(c.Target) && c.Root.valid()
}

type localSeal struct {
	Instance  string `json:"instance_id"`
	Count     int    `json:"initial_count"`
	Catalog   string `json:"catalog_digest"`
	Inventory string `json:"inventory_digest"`
}
type localReady struct {
	Instance string `json:"instance_id"`
	Seal     string `json:"seal_digest"`
}
type localRepo struct {
	dot    *Root
	root   string
	config LocalConfig
	db     *registrydb.RepoDB
}

func (r *localRepo) Close() {
	if r.db != nil {
		r.db.Close()
	}
	r.dot.Close()
}
func openLocalRoot(p string) (*Root, error) {
	id, e := ObserveRoot(p)
	if e != nil {
		return nil, e
	}
	return OpenRoot(p, id)
}
func (r *localRepo) lock(ctx context.Context, name string, exclusive bool) (func(), error) {
	fd, e := r.dot.open("locks/"+name, unix.O_RDWR|unix.O_NOFOLLOW)
	if e != nil {
		return nil, e
	}
	st, e := stat(fd)
	if e != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0777 != 0600 {
		unix.Close(fd)
		return nil, ErrUnsafe
	}
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	for {
		if e = unix.Flock(fd, mode|unix.LOCK_NB); e == nil {
			break
		}
		if !errors.Is(e, unix.EWOULDBLOCK) {
			unix.Close(fd)
			return nil, e
		}
		select {
		case <-ctx.Done():
			unix.Close(fd)
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if e = r.dot.checkPath("locks/"+name, st); e != nil {
		unix.Close(fd)
		return nil, e
	}
	return func() { unix.Close(fd) }, nil
}
func readLocalJSON(r *Root, name string, v any) ([]byte, error) {
	raw, e := r.ReadFile(name, history.MaxAssetBytes)
	if e != nil {
		return nil, e
	}
	payload, e := decodeRecord(raw)
	if e != nil {
		return nil, e
	}
	if e = decodeStrictJSON(payload, v); e != nil {
		return nil, e
	}
	canon, e := json.Marshal(v)
	if e != nil || !bytes.Equal(canon, payload) {
		return nil, ErrUnsafe
	}
	return raw, nil
}
func createLocalJSON(r *Root, name string, v any) error {
	p, e := json.Marshal(v)
	if e != nil {
		return e
	}
	p, e = encodeRecord(p)
	if e != nil {
		return e
	}
	return createLocalFile(r, name, p)
}
func openLocalRepo(ctx context.Context, root string, gate bool) (*localRepo, error) {
	dot, e := openLocalRoot(filepath.Join(root, ".dot"))
	if e != nil {
		return nil, e
	}
	rr := &localRepo{dot: dot, root: root}
	fail := func(e error) (*localRepo, error) { rr.Close(); return nil, e }
	if e = registryPrivateDir(dot); e != nil {
		return fail(e)
	}
	raw, e := readLocalJSON(dot, "config", &rr.config)
	if e != nil || !rr.config.valid() {
		return fail(ErrUnsafe)
	}
	if _, e = registryFiles(dot); e != nil {
		return fail(e)
	}
	rr.db, e = registrydb.OpenRepo(ctx, filepath.Join(dot.path, registryDatabaseName), registrydb.RepoMeta{Instance: rr.config.Instance, Repository: rr.config.Repository, ConfigDigest: digestText(raw)})
	if e != nil {
		return fail(e)
	}
	if gate {
		unlock, e := rr.lock(ctx, "structure", false)
		if e != nil {
			return fail(e)
		}
		e = rr.checkReady(ctx, true)
		unlock()
		if e != nil {
			return fail(e)
		}
	}
	return rr, nil
}

// Nearest marker always wins, even malformed or a broken symlink.
func FindLocalRepo(path string) (root string, err error) {
	if !validAbsolute(path) {
		return "", ErrUnsafe
	}
	for p := path; p != "/"; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if os.IsPermission(e) {
			return "", e
		}
		if e == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			if _, e = os.Lstat(filepath.Join(p, ".dot")); e == nil {
				return p, nil
			} else if !os.IsNotExist(e) {
				return "", e
			}
		} else if e == nil || !os.IsNotExist(e) {
			return "", ErrUnsafe
		}
	}
	return "", ErrNotRepository
}
func (r *localRepo) checkReady(ctx context.Context, sync bool) error {
	var ready localReady
	_, e := readLocalJSON(r.dot, "ready", &ready)
	if e != nil {
		if errors.Is(e, unix.ENOENT) {
			return ErrPublication
		}
		return ErrUnsafe
	}
	var seal localSeal
	raw, e := readLocalJSON(r.dot, "publish-seal", &seal)
	if e != nil {
		return ErrUnsafe
	}
	d, e := r.db.Seal(ctx)
	if e != nil || d != digestText(raw) || ready.Seal != d || ready.Instance != r.config.Instance || seal.Instance != r.config.Instance {
		return ErrUnsafe
	}
	if sync {
		return syncDir(r.dot)
	}
	return nil
}
func (r *localRepo) publishReady(ctx context.Context) error {
	var seal localSeal
	raw, e := readLocalJSON(r.dot, "publish-seal", &seal)
	if e != nil || seal.Instance != r.config.Instance {
		return ErrUnsafe
	}
	d, e := r.db.Seal(ctx)
	if e != nil || d != digestText(raw) {
		return ErrUnsafe
	}
	// Deterministic temp belongs only to this exact sealed instance. Never
	// overwrite an unknown existing marker; sync and reverify retained temp.
	tmp := "ready-" + r.config.Instance
	ready := localReady{r.config.Instance, d}
	if e = createLocalJSON(r.dot, tmp, ready); errors.Is(e, unix.EEXIST) {
		var old localReady
		raw, e2 := readLocalJSON(r.dot, tmp, &old)
		if e2 != nil || old != ready {
			return ErrUnsafe
		}
		e = syncFileBytes(r.dot, tmp, raw)
	}
	if e != nil {
		return e
	}
	if e = unix.Renameat2(r.dot.fd, tmp, r.dot.fd, "ready", unix.RENAME_NOREPLACE); e != nil {
		return e
	}
	return r.checkReady(ctx, true)
}
func (r *localRepo) locate(path string, implicit bool) (registrydb.WorkspaceRow, error) {
	if path == r.root {
		return registrydb.WorkspaceRow{}, ErrUnmanaged
	}
	rel, e := filepath.Rel(r.root, path)
	if e != nil || rel == "." || strings.HasPrefix(rel, "../") || rel == ".." {
		return registrydb.WorkspaceRow{}, ErrUnsafe
	}
	name, _, nested := strings.Cut(rel, "/")
	if nested && !implicit || !history.ValidStrandName(name) {
		return registrydb.WorkspaceRow{}, ErrUnsafe
	}
	if nested {
		actual, e := openLocalRoot(path)
		if e != nil {
			return registrydb.WorkspaceRow{}, e
		}
		actual.Close()
	}
	w, e := r.db.Workspace(context.Background(), name)
	if errors.Is(e, sql.ErrNoRows) {
		return w, ErrUnmanaged
	}
	return w, e
}
func LocalRepositoryConfig(ctx context.Context, path string) (LocalConfig, string, error) {
	root, e := FindLocalRepo(path)
	if e != nil {
		return LocalConfig{}, "", e
	}
	r, e := openLocalRepo(ctx, root, true)
	if e != nil {
		return LocalConfig{}, root, e
	}
	defer r.Close()
	return r.config, root, nil
}
func LocateLocalWorkspace(ctx context.Context, path string, implicit bool) (CheckoutSelection, LocalConfig, string, error) {
	root, e := FindLocalRepo(path)
	if e != nil {
		return CheckoutSelection{}, LocalConfig{}, "", e
	}
	r, e := openLocalRepo(ctx, root, true)
	if e != nil {
		return CheckoutSelection{}, LocalConfig{}, "", e
	}
	defer r.Close()
	w, e := r.locate(path, implicit)
	if e != nil {
		return CheckoutSelection{}, r.config, root, e
	}
	if w.Phase != "REGISTERED" {
		return CheckoutSelection{}, r.config, root, ErrAddIncomplete
	}
	return CheckoutSelection{Root: filepath.Join(root, w.Name), Repository: r.config.Repository, Strand: w.Strand}, r.config, root, nil
}
func (r *localRepo) matchesLocalState(s stateRecord, w registrydb.WorkspaceRow, live *Root) bool {
	return s.Version == 2 && s.Workspace == w.ID && s.Strand == w.Strand && s.Repository == r.config.Repository && s.Profile == r.config.Profile && s.Principal == r.config.Principal && s.Authority == r.config.Authority && s.matchesLive(live)
}
func (r *localRepo) openRecord(w registrydb.WorkspaceRow, live *Root, exclusive bool) (*RecordDir, stateRecord, error) {
	var s stateRecord
	var anchor diskRoot
	if decodeStrictJSON(w.Root, &anchor) != nil || anchor.Device != decimalText(live.id.Device) || anchor.Inode != decimalText(live.id.Inode) || filepath.Base(live.path) != w.Name {
		return nil, s, ErrUnsafe
	}
	slot, e := openChild(r.dot, "workspaces/"+w.ID)
	if e != nil {
		return nil, s, e
	}
	defer slot.Close()
	d, e := LockRecords(slot.path, slot.id, exclusive)
	if e != nil {
		return nil, s, e
	}
	fail := func(e error) (*RecordDir, stateRecord, error) { d.Close(); return nil, stateRecord{}, e }
	raw, e := d.ReadRecord()
	if e != nil {
		return fail(e)
	}
	s, e = decodeState(raw)
	if e != nil || !r.matchesLocalState(s, w, live) {
		return fail(ErrUnsafe)
	}
	if exclusive {
		if e = d.syncSelectedRecord(raw); e != nil {
			return fail(e)
		}
	}
	return d, s, nil
}
func openLocalRecord(ctx context.Context, regPath string, live *Root, exclusive bool) (*RecordDir, stateRecord, error) {
	r, e := openLocalRepo(ctx, filepath.Dir(regPath), true)
	if e != nil {
		return nil, stateRecord{}, e
	}
	defer r.Close()
	w, e := r.locate(live.path, false)
	if e != nil || w.Phase != "REGISTERED" {
		return nil, stateRecord{}, ErrUnsafe
	}
	return r.openRecord(w, live, exclusive)
}
func (r *localRepo) makeSlot(w registrydb.WorkspaceRow) (*Root, error) {
	parent, e := openChild(r.dot, "workspaces")
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	if e = unix.Mkdirat(parent.fd, w.ID, 0700); e != nil && !errors.Is(e, unix.EEXIST) {
		return nil, e
	}
	slot, e := openChild(parent, w.ID)
	if e != nil {
		return nil, e
	}
	fail := func(e error) (*Root, error) { slot.Close(); return nil, e }
	if e = registryPrivateDir(slot); e != nil {
		return fail(e)
	}
	if e = createLocalFile(slot, "lock", nil); e != nil && !errors.Is(e, unix.EEXIST) {
		return fail(e)
	}
	if e = syncFileBytes(slot, "lock", nil); e != nil {
		return fail(e)
	}
	if e = unix.Mkdirat(slot.fd, "generations", 0700); e != nil && !errors.Is(e, unix.EEXIST) {
		return fail(e)
	}
	g, e := openChild(slot, "generations")
	if e != nil {
		return fail(e)
	}
	e = syncDir(g)
	g.Close()
	if e != nil {
		return fail(e)
	}
	if e = syncDir(slot); e != nil {
		return fail(e)
	}
	if e = syncDir(parent); e != nil {
		return fail(e)
	}
	return slot, nil
}
func (r *localRepo) newState(w registrydb.WorkspaceRow, live *Root) stateRecord {
	return stateRecord{Version: 2, Workspace: w.ID, RootPath: w.Name, Root: rootRecord(live.id), Repository: r.config.Repository, Strand: w.Strand, Principal: r.config.Principal, Authority: r.config.Authority, Profile: r.config.Profile, Phase: "INITIALIZING", Carry: []string{}}
}
func writeLocalState(slot *Root, s stateRecord) error {
	raw, e := encodeState(s)
	if e != nil {
		return e
	}
	raw, e = encodeRecord(raw)
	if e != nil {
		return e
	}
	if e = createProtectedFile(slot, "state", raw); e != nil {
		return e
	}
	return syncDir(slot)
}
func filesFromSnapshot(req wire.SnapshotRequest, m wire.SnapshotData) (map[string]store.File, error) {
	if _, e := wire.EncodeSnapshotManifest(req, m.Manifest); e != nil {
		return nil, e
	}
	files := map[string]store.File{}
	wanted := map[string]bool{}
	for p, v := range m.Manifest.Entries {
		b, ok := m.Contents[v.Content.Digest]
		if !ok || history.CheckContent(v.Content, b) != nil {
			return nil, history.ErrIntegrity
		}
		files[p] = store.File{Entry: v, Bytes: b}
		wanted[digestText(b)] = true
	}
	if len(wanted) != len(m.Contents) {
		return nil, history.ErrIntegrity
	}
	return files, nil
}
func writeLocalLive(ctx context.Context, live *Root, files map[string]store.File) error {
	acts := checkoutActions(files)
	for _, a := range acts {
		if e := ctx.Err(); e != nil {
			return e
		}
		parent, e := openChild(live, filepath.Dir(a.Path))
		if e != nil {
			return e
		}
		if a.Dir {
			e = unix.Mkdirat(parent.fd, filepath.Base(a.Path), 0700)
		} else {
			e = createLocalFile(parent, filepath.Base(a.Path), files[a.Path].Bytes)
		}
		parent.Close()
		if e != nil {
			return e
		}
	}
	for i := len(acts) - 1; i >= 0; i-- {
		a := acts[i]
		if a.Dir {
			d, e := openChild(live, a.Path)
			if e != nil {
				return e
			}
			e = syncDir(d)
			d.Close()
			if e != nil {
				return e
			}
		}
	}
	return syncDir(live)
}

// Private first-clone build: no per-member recovery journal or registration
// transaction. Base/live bytes are separate, and each final object durable.
func (r *localRepo) buildCloneMember(ctx context.Context, c wire.CatalogStrand, b sshtransport.BatchResult) (registrydb.WorkspaceRow, error) {
	var w registrydb.WorkspaceRow
	if !history.ValidStrandName(c.Name) || c.StrandID != b.Member.Request.StrandID || c.RevisionID != uuidText(b.Data.Manifest.Revision) || c.Sequence != decimalText(b.Data.Manifest.Sequence) {
		return w, history.ErrIntegrity
	}
	parent, e := openLocalRoot(r.root)
	if e != nil {
		return w, e
	}
	defer parent.Close()
	if e = unix.Mkdirat(parent.fd, c.Name, 0700); e != nil {
		return w, e
	}
	live, e := openChild(parent, c.Name)
	if e != nil {
		return w, e
	}
	defer live.Close()
	uid, e := history.AllocateUUID()
	if e != nil {
		return w, e
	}
	anchor, _ := json.Marshal(rootRecord(live.id))
	w = registrydb.WorkspaceRow{ID: uuidText(uid), Name: c.Name, Strand: c.StrandID, Phase: "REGISTERED", Root: anchor}
	slot, e := r.makeSlot(w)
	if e != nil {
		return w, e
	}
	defer slot.Close()
	s := r.newState(w, live)
	s.KnownHead = &wire.LogPin{RevisionID: c.RevisionID, Sequence: c.Sequence}
	files, e := filesFromSnapshot(b.Member.Request, b.Data)
	if e != nil {
		return w, e
	}
	base, manifest, e := prepareBase(s, b.Data.Manifest.Revision, b.Data.Manifest.Sequence, b.Data.Manifest.Digest, files)
	if e != nil {
		return w, e
	}
	gen, e := openChild(slot, "generations")
	if e != nil {
		return w, e
	}
	defer gen.Close()
	g, e := mkdirGeneration(gen, base.Generation.ID)
	if e != nil {
		return w, e
	}
	defer g.Close()
	tree, e := mkdirGeneration(g, "files")
	if e != nil {
		return w, e
	}
	defer tree.Close()
	if e = writeGenerationTree(ctx, tree, files); e != nil {
		return w, e
	}
	if e = newGenerationFile(g, "manifest", manifest); e != nil {
		return w, e
	}
	if e = syncDir(g); e != nil {
		return w, e
	}
	if e = syncDir(gen); e != nil {
		return w, e
	}
	if e = writeLocalLive(ctx, live, files); e != nil {
		return w, e
	}
	s.Base = base
	s.Phase = "READY"
	if e = writeLocalState(slot, s); e != nil {
		return w, e
	}
	return w, nil
}
func (r *localRepo) inventory(ctx context.Context, verify bool) (string, int, error) {
	rows, e := r.db.Workspaces(ctx)
	if e != nil {
		return "", 0, e
	}
	h := sha256.New()
	for _, w := range rows {
		if w.Phase != "REGISTERED" {
			return "", 0, ErrUnsafe
		}
		live, e := openLocalRoot(filepath.Join(r.root, w.Name))
		if e != nil {
			return "", 0, e
		}
		d, s, e := r.openRecord(w, live, false)
		if e != nil {
			live.Close()
			return "", 0, e
		}
		raw, e := d.ReadRecord()
		if e == nil && verify {
			var base map[string]store.File
			base, e = readBase(ctx, d, s)
			if e == nil {
				var sc *ScanResult
				sc, e = live.Scan(ctx, base, s.Carry, nil)
				if e == nil && (len(sc.Changes) != 0 || sc.Entries != len(checkoutActions(base))) {
					e = ErrUnsafe
				}
			}
		}
		d.Close()
		live.Close()
		if e != nil {
			return "", 0, e
		}
		b, _ := json.Marshal(w)
		fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
		fmt.Fprintf(h, "%d:", len(raw))
		h.Write(raw)
	}
	if verify && r.config.Kind == "clone" {
		root, e := openLocalRoot(r.root)
		if e != nil {
			return "", 0, e
		}
		root.child = true
		children, e := root.listBounded(".", registrydb.MaxClaims+1, registrydb.MaxClaims+1)
		root.Close()
		if e != nil || len(children) != len(rows)+1 {
			return "", 0, ErrUnsafe
		}
		seen := map[string]bool{".dot": true}
		for _, w := range rows {
			seen[w.Name] = true
		}
		for _, n := range children {
			if !seen[n] {
				return "", 0, ErrUnsafe
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), len(rows), nil
}

func createLocalFile(r *Root, name string, data []byte) error {
	if r.Check() != nil || filepath.Base(name) != name || r.validateRelative(name) != nil {
		return ErrUnsafe
	}
	fd, e := unix.Openat(r.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	n, e := f.Write(data)
	if e != nil {
		return e
	}
	if n != len(data) {
		return ErrUnsafe
	}
	syncSpan := e4metrics.Start("workspace_file_fsync")
	e = f.Sync()
	syncSpan.Done()
	if e != nil {
		return e
	}
	st, e := stat(fd)
	if e != nil {
		return e
	}
	return r.checkPath(name, st)
}

func InspectLocalRepository(ctx context.Context, root string) (LocalConfig, error) {
	r, e := openLocalRepo(ctx, root, false)
	if e != nil {
		return LocalConfig{}, e
	}
	defer r.Close()
	unlock, e := r.lock(ctx, "structure", false)
	if e != nil {
		return r.config, e
	}
	defer unlock()
	return r.config, r.checkReady(ctx, true)
}
func VerifyLocalRepo(ctx context.Context, root string) error {
	r, e := openLocalRepo(ctx, root, true)
	if e != nil {
		return e
	}
	defer r.Close()
	if e = r.db.VerifyRepo(ctx); e != nil {
		return e
	}
	rows, e := r.db.Workspaces(ctx)
	if e != nil {
		return e
	}
	for _, w := range rows {
		if w.Phase != "REGISTERED" {
			return ErrUnsafe
		}
		live, e := openLocalRoot(filepath.Join(root, w.Name))
		if e != nil {
			return e
		}
		d, s, e := r.openRecord(w, live, false)
		if e == nil {
			_, e = readBase(ctx, d, s)
			d.Close()
		}
		live.Close()
		if e != nil {
			return e
		}
	}
	return nil
}
