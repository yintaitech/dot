//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type LocalInitResult struct {
	Instance      string `json:"instance_id"`
	Repository    string `json:"repository_id"`
	Count         int    `json:"member_count"`
	BatchSessions int    `json:"batch_sessions"`
	State         string `json:"local_state"`
}

func localCatalog(ctx context.Context, p sshtransport.Profile, original, stage, repo, label string) (wire.CatalogResult, error) {
	return sshtransport.RunCatalog(ctx, p, original, wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: repo, Name: label}, stage)
}
func localAdmit(ctx context.Context, p sshtransport.Profile, original, stage, repo string) error {
	_, e := sshtransport.RunCatalog(ctx, p, original, wire.CatalogRequest{Operation: "repository_admit_v1", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: repo}, stage)
	return e
}
func createLocalRepo(ctx context.Context, root string, c LocalConfig) (*localRepo, error) {
	if !c.valid() {
		return nil, ErrUnsafe
	}
	live, e := openLocalRoot(root)
	if e != nil {
		return nil, e
	}
	defer live.Close()
	if e = unix.Mkdirat(live.fd, ".dot", 0700); e != nil {
		return nil, e
	}
	d, e := openLocalRoot(filepath.Join(root, ".dot"))
	if e != nil {
		return nil, e
	}
	r := &localRepo{dot: d, root: root, config: c}
	fail := func(e error) (*localRepo, error) { r.Close(); return nil, e }
	if e = createLocalJSON(d, "config", c); e != nil {
		return fail(e)
	}
	raw, e := d.ReadFile("config", history.MaxAssetBytes)
	if e != nil {
		return fail(e)
	}
	for _, n := range []string{"workspaces", "locks"} {
		if e = unix.Mkdirat(d.fd, n, 0700); e != nil {
			return fail(e)
		}
	}
	locks, e := openChild(d, "locks")
	if e != nil {
		return fail(e)
	}
	e = createLocalFile(locks, "structure", nil)
	if e == nil {
		e = syncDir(locks)
	}
	locks.Close()
	if e != nil {
		return fail(e)
	}
	fd, e := unix.Openat(d.fd, registryDatabaseName, unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if e != nil {
		return fail(e)
	}
	e = unix.Fsync(fd)
	unix.Close(fd)
	if e != nil {
		return fail(e)
	}
	r.db, e = registrydb.InitializeRepo(ctx, filepath.Join(d.path, registryDatabaseName), registrydb.RepoMeta{Instance: c.Instance, Repository: c.Repository, ConfigDigest: digestText(raw)})
	if e != nil {
		return fail(e)
	}
	if e = syncDir(d); e != nil {
		return fail(e)
	}
	return r, nil
}
func (r *localRepo) finishPrivate(ctx context.Context, catalog string, count int) error {
	stage := e4metrics.Start("local_clone_inventory_verify")
	inventory, n, e := r.inventory(ctx, true)
	stage.Done()
	if e != nil {
		return e
	}
	if count != n {
		return ErrUnsafe
	}
	persist := e4metrics.Start("local_clone_final_private_persist")
	defer persist.Done()
	if e = r.db.VerifyRepo(ctx); e != nil {
		return e
	}
	seal := localSeal{Instance: r.config.Instance, Count: n, Catalog: catalog, Inventory: inventory}
	if e = createLocalJSON(r.dot, "publish-seal", seal); e != nil {
		return e
	}
	raw, e := r.dot.ReadFile("publish-seal", history.MaxAssetBytes)
	if e != nil {
		return e
	}
	if e = r.db.SetSeal(ctx, digestText(raw)); e != nil {
		return e
	}
	if e = r.db.Checkpoint(ctx); e != nil {
		return e
	}
	if e = r.db.Close(); e != nil {
		return e
	}
	r.db = nil
	for _, name := range []string{"workspaces", "locks"} {
		d, e := openChild(r.dot, name)
		if e != nil {
			return e
		}
		e = syncDir(d)
		d.Close()
		if e != nil {
			return e
		}
	}
	fd, e := r.dot.open(registryDatabaseName, unix.O_RDONLY)
	if e != nil {
		return e
	}
	e = unix.Fsync(fd)
	unix.Close(fd)
	if e != nil {
		return e
	}
	if e = syncDir(r.dot); e != nil {
		return e
	}
	root, e := openLocalRoot(r.root)
	if e != nil {
		return e
	}
	defer root.Close()
	return syncDir(root)
}
func (r *localRepo) cloneMembers(ctx context.Context, p sshtransport.Profile, stage string, cat wire.CatalogResult, digest string) (int, error) {
	sessions := 0
	for start := 0; start < len(cat.Strands); {
		count := min(wire.MaxBatchMembers, len(cat.Strands)-start)
		h := wire.BatchHeader{Operation: "snapshot_batch_v1", Authority: p.AuthorityID, Activation: p.ActivationID, Principal: p.PrincipalID, Repository: r.config.Repository, Plan: digest}
		fetch := e4metrics.Start("local_clone_batch_fetch")
		batch, e := sshtransport.RunSnapshotBatch(ctx, p, r.config.Authority, stage, h, count, func(i int) (wire.BatchMember, map[binding.Digest][]byte, error) {
			v := cat.Strands[start+i]
			return wire.BatchMember{Operation: "batch_member", Request: wire.SnapshotRequest{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: v.RepositoryID, StrandID: v.StrandID, RevisionID: v.RevisionID}, Sequence: v.Sequence}, nil, nil
		})
		fetch.Done()
		if e != nil {
			return sessions, e
		}
		if len(batch) == 0 || len(batch) > count {
			return sessions, ErrUnsafe
		}
		sessions++
		build := e4metrics.Start("local_clone_batch_build_wall")
		rows := make([]registrydb.WorkspaceRow, len(batch))
		errs := make([]error, len(batch))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, b := range batch {
			sem <- struct{}{}
			wg.Add(1)
			go func(i int, b sshtransport.BatchResult) {
				defer wg.Done()
				defer func() { <-sem }()
				rows[i], errs[i] = r.buildCloneMember(ctx, cat.Strands[start+i], b)
			}(i, b)
		}
		wg.Wait()
		build.Done()
		for _, e = range errs {
			if e != nil {
				return sessions, e
			}
		}
		write := e4metrics.Start("local_clone_batch_sqlite_write")
		e = r.db.Write(ctx, func(tx *sql.Tx) error {
			stmt, e := tx.PrepareContext(ctx, "INSERT INTO workspace VALUES(?,?,?,?,?)")
			if e != nil {
				return e
			}
			defer stmt.Close()
			for _, w := range rows {
				if _, e = stmt.ExecContext(ctx, w.ID, w.Name, w.Strand, w.Phase, w.Root); e != nil {
					return e
				}
			}
			return nil
		})
		write.Done()
		if e != nil {
			return sessions, e
		}
		e4metrics.Count("local_clone_member_rows", uint64(len(batch)))
		start += len(batch)
	}
	return sessions, nil
}

// discardPrivateClone is only called for the exact directory this process
// created, before any publication rename was attempted. Symlinks are not
// followed, and an unexpected mount or replacement is left untouched.
func discardPrivateClone(parent, private *Root) {
	if private.Check() != nil || parent.Check() != nil || filepath.Dir(private.path) != parent.path || !strings.HasPrefix(filepath.Base(private.path), ".dot-init-") {
		return
	}
	if e := filepath.WalkDir(private.path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			id, e := ObserveRoot(p)
			if e != nil || id.Device != private.id.Device || id.Mount != private.id.Mount {
				return ErrUnsafe
			}
		}
		return nil
	}); e != nil {
		return
	}
	if private.Check() != nil || parent.Check() != nil {
		return
	}
	// RemoveAll never follows symlink entries. The private tree is owned by
	// the trusted editor, and only the known unpublished path is removed.
	if os.RemoveAll(private.path) == nil {
		_ = syncDir(parent)
	}
}

// localPublishRename reports whether publication happened or cannot be
// ruled out. Linux RENAME_NOREPLACE returning EEXIST is a definitive
// nonpublication: only there may the already verified private stage be
// discarded after this attempt. Any other failure remains conservative.
func localPublishRename(source *Root, oldName string, target *Root, newName string) (bool, error) {
	e := unix.Renameat2(source.fd, oldName, target.fd, newName, unix.RENAME_NOREPLACE)
	return !errors.Is(e, unix.EEXIST), e
}

// InitializeLocal builds a private repository, never a collection of normal
// checkout transactions. Publication is one no-replace rename.
func InitializeLocal(ctx context.Context, p sshtransport.Profile, profile, stage, repo, label, target, kind, confirm string) (LocalInitResult, error) {
	var z LocalInitResult
	if !validAbsolute(target) || (kind != "clone" && kind != "init") {
		return z, store.ErrInvalidInput
	}
	original, e := p.Binding()
	if e != nil {
		return z, e
	}
	if confirm != "" {
		return confirmLocal(ctx, p, stage, repo, label, target, kind, confirm)
	}
	if _, e := FindLocalRepo(target); e == nil || !errors.Is(e, ErrNotRepository) {
		return z, ErrUnsafe
	}
	parent, e := openLocalRoot(filepath.Dir(target))
	if e != nil {
		return z, e
	}
	defer parent.Close()
	var actual unix.Stat_t
	exists := unix.Fstatat(parent.fd, filepath.Base(target), &actual, unix.AT_SYMLINK_NOFOLLOW)
	if kind == "clone" && !errors.Is(exists, unix.ENOENT) {
		return z, ErrUnsafe
	}
	var initialRoot diskRoot
	if kind == "init" {
		if exists != nil || actual.Mode&unix.S_IFMT != unix.S_IFDIR {
			return z, ErrUnsafe
		}
		real, e := openLocalRoot(target)
		if e != nil {
			return z, e
		}
		initialRoot = rootRecord(real.id)
		real.Close()
		count := 0
		e = filepath.WalkDir(target, func(path string, entry os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			count++
			if count > history.MaxEntries*2 {
				return history.ErrLimit
			}
			if path != target && entry.Name() == ".dot" {
				return ErrUnsafe
			}
			return nil
		})
		if e != nil {
			return z, e
		}
	}
	catalogSpan := e4metrics.Start("local_clone_catalog")
	cat, e := localCatalog(ctx, p, original, stage, repo, label)
	catalogSpan.Done()
	if e != nil {
		return z, e
	}
	if cat.Repository == nil || len(cat.Strands) > registrydb.MaxClaims || kind == "init" && len(cat.Strands) != 0 {
		return z, ErrUnsafe
	}
	spec, e := wire.RepositoryCatalogSpec(cat)
	if e != nil {
		return z, e
	}
	uid, e := history.AllocateUUID()
	if e != nil {
		return z, e
	}
	tmp, e := os.MkdirTemp(parent.path, ".dot-init-")
	if e != nil {
		return z, e
	}
	private, e := openLocalRoot(tmp)
	if e != nil {
		return z, e
	}
	defer private.Close()
	publicationAttempted := false
	defer func() {
		if !publicationAttempted {
			discardPrivateClone(parent, private)
		}
	}()
	if kind == "clone" {
		initialRoot = rootRecord(private.id)
	}
	config := LocalConfig{Version: 4, Instance: uuidText(uid), Repository: cat.Repository.RepositoryID, Label: cat.Repository.Name, Principal: p.PrincipalID, Authority: original, Profile: profile, Kind: kind, Target: target, Root: initialRoot}
	initSpan := e4metrics.Start("local_clone_registry_init")
	r, e := createLocalRepo(ctx, tmp, config)
	initSpan.Done()
	if e != nil {
		return z, e
	}
	defer r.Close()
	z = LocalInitResult{Instance: config.Instance, Repository: config.Repository, Count: len(cat.Strands), State: "INITIALIZING"}
	if kind == "clone" {
		z.BatchSessions, e = r.cloneMembers(ctx, p, stage, cat, spec.Digest)
		if e != nil {
			return z, e
		}
	}
	if e = r.finishPrivate(ctx, spec.Digest, len(cat.Strands)); e != nil {
		return z, e
	}
	publish := e4metrics.Start("local_clone_final_publish")
	defer publish.Done()
	unlock, e := r.lock(ctx, "structure", true)
	if e != nil {
		return z, e
	}
	defer unlock()
	if e = syncDir(parent); e != nil {
		return z, e
	}
	if kind == "clone" {
		if e = localAdmit(ctx, p, original, stage, config.Repository); e != nil {
			return z, e
		}
		if e = parent.Check(); e != nil {
			return z, e
		}
		if publicationAttempted, e = localPublishRename(parent, filepath.Base(tmp), parent, filepath.Base(target)); e != nil {
			return z, e
		}
		if e = syncDir(parent); e != nil {
			return z, ErrPublication
		}
	} else {
		real, e := openLocalRoot(target)
		if e != nil {
			return z, e
		}
		defer real.Close()
		if rootRecord(real.id) != initialRoot {
			return z, ErrUnsafe
		}
		latest, e := localCatalog(ctx, p, original, stage, config.Repository, "")
		if e != nil || len(latest.Strands) != 0 {
			return z, ErrUnsafe
		}
		if publicationAttempted, e = localPublishRename(private, ".dot", real, ".dot"); e != nil {
			return z, e
		}
		if e = syncDir(real); e != nil {
			return z, ErrPublication
		}
		if e = syncDir(private); e != nil {
			return z, ErrPublication
		}
		// Private empty directory belongs to this initialization only.
		if e = unix.Unlinkat(parent.fd, filepath.Base(tmp), unix.AT_REMOVEDIR); e != nil {
			return z, ErrPublication
		}
		if e = syncDir(parent); e != nil {
			return z, ErrPublication
		}
	}
	published, e := openLocalRepo(ctx, target, false)
	if e != nil {
		return z, ErrPublication
	}
	defer published.Close()
	if published.config != config {
		return z, ErrPublication
	}
	if e = published.publishReady(ctx); e != nil {
		return z, ErrPublication
	}
	z.State = "READY"
	return z, nil
}
func confirmLocal(ctx context.Context, p sshtransport.Profile, stage, repo, label, target, kind, instance string) (LocalInitResult, error) {
	var z LocalInitResult
	r, e := openLocalRepo(ctx, target, false)
	if e != nil {
		return z, e
	}
	defer r.Close()
	unlock, e := r.lock(ctx, "structure", true)
	if e != nil {
		return z, e
	}
	defer unlock()
	if r.config.Instance != instance || r.config.Kind != kind || r.config.Principal != p.PrincipalID || !p.AllowsOriginal(r.config.Authority) || repo != "" && repo != r.config.Repository || label != "" && label != r.config.Label {
		return z, ErrUnsafe
	}
	var seal localSeal
	raw, e := readLocalJSON(r.dot, "publish-seal", &seal)
	if e != nil || seal.Instance != instance {
		return z, ErrUnsafe
	}
	d, e := r.db.Seal(ctx)
	if e != nil || d != digestText(raw) {
		return z, ErrUnsafe
	}
	z = LocalInitResult{Instance: instance, Repository: r.config.Repository, Count: seal.Count, State: "INITIALIZING"}
	if e = r.checkReady(ctx, true); e == nil {
		z.State = "READY"
		return z, nil
	} else if !errors.Is(e, ErrPublication) {
		return z, e
	}
	live, e := openLocalRoot(target)
	if e != nil {
		return z, e
	}
	defer live.Close()
	if target != r.config.Target || rootRecord(live.id) != r.config.Root {
		return z, ErrUnsafe
	}
	inv, n, e := r.inventory(ctx, true)
	if e != nil || n != seal.Count || inv != seal.Inventory {
		return z, ErrUnsafe
	}
	if e = r.db.VerifyRepo(ctx); e != nil {
		return z, e
	}
	if e = r.db.Checkpoint(ctx); e != nil {
		return z, e
	}
	if e = syncDir(r.dot); e != nil {
		return z, e
	}
	if e = syncDir(live); e != nil {
		return z, e
	}
	parent, e := openLocalRoot(filepath.Dir(target))
	if e != nil {
		return z, e
	}
	defer parent.Close()
	if e = syncDir(parent); e != nil {
		return z, e
	}
	if e = localAdmit(ctx, p, r.config.Authority, stage, r.config.Repository); e != nil {
		return z, e
	}
	if e = r.publishReady(ctx); e != nil {
		return z, e
	}
	z.State = "READY"
	return z, nil
}
