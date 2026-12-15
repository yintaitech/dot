//go:build linux

package workspace

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// A collection is a local coordination record, not a Repository Revision.
// All assets and accepted bases remain in existing Strand workspaces.
// Collection metadata is protected and serialized in the existing registry.
type collectionPin struct {
	Strand   string `json:"strand_id"`
	Name     string `json:"name"`
	Revision string `json:"revision_id"`
	Sequence string `json:"sequence"`
}
type collectionRecord struct {
	ID              string          `json:"id"`
	Path            string          `json:"root_path"`
	Parent          diskRoot        `json:"parent"`
	Root            *diskRoot       `json:"root"`
	Staged          *diskRoot       `json:"staged"`
	Repository      string          `json:"repository_id"`
	Name            string          `json:"repository_name"`
	Principal       string          `json:"principal_id"`
	Authority       string          `json:"authority_binding"`
	Profile         string          `json:"profile"`
	Ready           bool            `json:"ready"`
	RefreshRequired bool            `json:"refresh_required,omitempty"`
	CatalogBlocked  bool            `json:"catalog_blocked,omitempty"`
	Pins            []collectionPin `json:"pins"`
	Observed        []collectionPin `json:"observed,omitempty"`
}

func (c collectionRecord) valid() bool {
	if !validUUID(c.ID) || !validAbsolute(c.Path) || !c.Parent.valid() || !validUUID(c.Repository) || c.Name == "" ||
		!validUUID(c.Principal) || !validBinding(c.Authority) || c.Profile == "" || len(c.Profile) > 1024 ||
		c.Root != nil && !c.Root.valid() || c.Staged != nil && !c.Staged.valid() || c.Root != nil && c.Staged != nil ||
		c.Ready && c.Root == nil || c.CatalogBlocked && !c.RefreshRequired || c.Pins == nil || len(c.Pins) > wire.MaxCatalogRows {
		return false
	}
	if !validCollectionPins(c.Pins) {
		return false
	}
	if c.Observed != nil {
		if !validCollectionPins(c.Observed) || !c.RefreshRequired {
			return false
		}
		newer, err := comparePins(c.Pins, c.Observed)
		if err != nil || !newer {
			return false
		}
	}
	return true
}
func validCollectionPins(pins []collectionPin) bool {
	if pins == nil || len(pins) > wire.MaxCatalogRows {
		return false
	}
	for i, p := range pins {
		n, ok := parseDecimal(p.Sequence)
		if !validUUID(p.Strand) || !validUUID(p.Revision) || p.Name == "" || !ok || n > history.MaxRevisions || i > 0 && pins[i-1].Strand >= p.Strand {
			return false
		}
	}
	return true
}
func (c collectionRecord) latestPins() []collectionPin {
	if c.Observed != nil {
		return c.Observed
	}
	return c.Pins
}
func (c collectionRecord) member(path string) bool {
	if filepath.Dir(path) != c.Path {
		return false
	}
	key := filepath.Base(path)
	i := sort.Search(len(c.Pins), func(i int) bool { return c.Pins[i].Strand >= key })
	return i < len(c.Pins) && c.Pins[i].Strand == key
}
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
func collectionRoot(c collectionRecord) (RootIdentity, error) {
	var zero RootIdentity
	if c.Root == nil {
		return zero, ErrUnsafe
	}
	id, err := ObserveRoot(c.Path)
	if err != nil || rootRecord(id) != *c.Root {
		return zero, ErrUnsafe
	}
	parent, err := ObserveRoot(filepath.Dir(c.Path))
	if err != nil || rootRecord(parent) != c.Parent {
		return zero, ErrUnsafe
	}
	return id, nil
}

// Called by host adapter for nested registered child paths only. No caller
// may choose a new arbitrary parent; the protected collection is the anchor.
func CollectionParent(regPath string, regID RootIdentity, path, profile string) (RootIdentity, error) {
	var zero RootIdentity
	reg, err := LockRecords(regPath, regID, false)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	s, _, err := loadRegistry(reg)
	if err != nil {
		return zero, err
	}
	i := collectionAt(s, filepath.Dir(path))
	if i < 0 {
		return zero, ErrUnsafe
	}
	c := s.Collections[i]
	if c.Profile != profile || !c.member(path) {
		return zero, ErrUnsafe
	}
	return collectionRoot(c)
}

// Checked at the mutation boundary, not merely by CLI routing.
func guardCollectionSelection(reg *RecordDir, h CheckoutHost, q CheckoutSelection, authority string, init bool) (string, error) {
	s, _, err := loadRegistry(reg)
	if err != nil {
		return "", err
	}
	for _, c := range s.Collections {
		if disjoint(c.Path, q.Root) {
			continue
		}
		if init || !c.member(q.Root) || q.Repository != c.Repository || q.Strand != filepath.Base(q.Root) || h.ProfileName != c.Profile ||
			h.Profile.PrincipalID != c.Principal || !h.Profile.AllowsOriginal(c.Authority) {
			return "", ErrUnsafe
		}
		id, err := collectionRoot(c)
		if err != nil || h.WorkspaceParent != c.Path || id != h.WorkspaceParentID {
			return "", ErrUnsafe
		}
		authority = c.Authority
	}
	return authority, nil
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

type CollectionMember struct {
	Strand   string `json:"strand_id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Revision string `json:"target_revision_id"`
	Current  string `json:"local_revision_id,omitempty"`
	State    string `json:"state"`
}
type CollectionResult struct {
	Repository      string             `json:"repository_id"`
	Name            string             `json:"repository_name"`
	State           string             `json:"local_state"`
	Members         []CollectionMember `json:"members"`
	Updated         int                `json:"updated"`
	Skipped         int                `json:"skipped"`
	RefreshRequired bool               `json:"refresh_required"`
}

func collectionResult(c collectionRecord) CollectionResult {
	r := CollectionResult{Repository: c.Repository, Name: c.Name, State: "INCOMPLETE", RefreshRequired: c.RefreshRequired, Members: make([]CollectionMember, len(c.Pins))}
	for i, p := range c.Pins {
		r.Members[i] = CollectionMember{Strand: p.Strand, Name: p.Name, Path: p.Strand, Revision: p.Revision, State: "PENDING"}
	}
	return r
}
func collectionCatalog(ctx context.Context, h CheckoutHost, authority, repo, name string) (wire.CatalogResult, error) {
	return sshtransport.RunCatalog(ctx, h.Profile, authority, wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: repo, Name: name}, h.StageDir)
}
func catalogPins(r wire.CatalogResult) []collectionPin {
	p := make([]collectionPin, len(r.Strands))
	for i, v := range r.Strands {
		p[i] = collectionPin{v.StrandID, v.Name, v.RevisionID, v.Sequence}
	}
	return p
}
func comparePins(old, next []collectionPin) (bool, error) {
	diff := len(old) != len(next)
	for _, p := range old {
		i := sort.Search(len(next), func(i int) bool { return next[i].Strand >= p.Strand })
		if i == len(next) || next[i].Strand != p.Strand {
			return false, history.ErrIntegrity
		}
		n, _ := parseDecimal(next[i].Sequence)
		o, _ := parseDecimal(p.Sequence)
		if n < o || n == o && next[i].Revision != p.Revision || n > o && next[i].Revision == p.Revision {
			return false, history.ErrIntegrity
		}
		diff = diff || p != next[i]
	}
	return diff, nil
}

// The directory inode flock is distinct from the registry record lock,
// serializing collection operations without recursively holding registry
// locks across child transactions. Host editor quiescence remains required.
func lockCollectionCoordinator(h CheckoutHost) (func(), error) {
	r, err := OpenRoot(h.RegistryPath, h.RegistryID)
	if err != nil {
		return nil, err
	}
	fd, err := r.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		r.Close()
		return nil, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		r.Close()
		return nil, err
	}
	return func() { unix.Close(fd); r.Close() }, nil
}

func readCollection(h CheckoutHost, path string) (collectionRecord, bool, error) {
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, false)
	if err != nil {
		return collectionRecord{}, false, err
	}
	defer reg.Close()
	s, _, err := loadRegistry(reg)
	if err != nil {
		return collectionRecord{}, false, err
	}
	i := collectionAt(s, path)
	if i < 0 {
		return collectionRecord{}, false, nil
	}
	return s.Collections[i], true, nil
}

func CollectionProfile(regPath string, regID RootIdentity, path string) (string, bool, error) {
	c, found, err := readCollection(CheckoutHost{RegistryPath: regPath, RegistryID: regID}, path)
	return c.Profile, found, err
}

func checkCollectionChildren(c collectionRecord, r *Root, complete bool) error {
	names, err := r.List(".", history.MaxEntries)
	if err != nil {
		return err
	}
	if complete && len(names) != len(c.Pins) {
		return ErrUnsafe
	}
	for _, n := range names {
		if !c.member(filepath.Join(c.Path, n)) {
			return ErrUnsafe
		}
		child, e := openChild(r, n)
		if e != nil {
			return e
		}
		child.Close()
	}
	return nil
}

// SyncCollection downloads all independently pinned Strand snapshots. A
// durable incomplete plan is resumed exactly, even if remote heads moved.
// Existing Strand machinery performs verification, delta transfer and recovery.
func SyncCollection(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, restart ...bool) (CollectionResult, error) {
	return syncCollection(ctx, h, path, repo, name, clone, collectionCatalog, CheckoutInitial, restart...)
}

type fetchCollection func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error)
type materializeMember func(context.Context, CheckoutHost, CheckoutSelection) (CheckoutResult, error)

func syncCollection(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, restart ...bool) (CollectionResult, error) {
	return syncCollectionWithCapacity(ctx, h, path, repo, name, clone, fetch, materialize, maxRecord, restart...)
}

func syncCollectionWithCapacity(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, recordLimit int, restart ...bool) (CollectionResult, error) {
	var zero CollectionResult
	if !validAbsolute(path) || filepath.Dir(path) != h.WorkspaceParent || history.ValidatePath(filepath.Base(path)) != nil {
		return zero, store.ErrInvalidInput
	}
	unlock, err := lockCollectionCoordinator(h)
	if err != nil {
		return zero, err
	}
	defer unlock()
	authority, err := h.Profile.Binding()
	if err != nil {
		return zero, err
	}
	prior, exists, err := readCollection(h, path)
	if err != nil {
		return zero, err
	}
	if exists {
		if !h.Profile.AllowsOriginal(prior.Authority) || prior.Principal != h.Profile.PrincipalID || prior.Profile != h.ProfileName || clone && (repo != "" && repo != prior.Repository || name != "" && name != prior.Name) {
			return zero, ErrUnsafe
		}
		repo = prior.Repository
		name = ""
		if prior.CatalogBlocked && prior.Ready {
			r := collectionResult(prior)
			r.State = "STALE"
			return r, history.ErrLimit
		}

	} else if !clone {
		return zero, store.ErrInvalidInput
	}
	explicitRefresh := len(restart) == 1 && restart[0]
	if len(restart) > 1 || clone && explicitRefresh {
		return zero, store.ErrInvalidInput
	}
	// Abandon only the collection plan, never a child transaction. Require
	// registered children to be clean READY (missing not-yet-started members
	// are safe). All recovery/unknown work must be completed first.
	if explicitRefresh && exists {
		if err = canRefreshCollection(ctx, h, prior); err != nil {
			return collectionResult(prior), err
		}
	}
	catalog, err := fetch(ctx, h, authority, repo, name)
	original := authority
	if exists {
		original = prior.Authority
	}
	if err != nil {
		return zero, err
	}
	if catalog.Repository == nil {
		return zero, history.ErrIntegrity
	}
	pins := catalogPins(catalog)
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	s, raw, err := loadRegistry(reg)
	if err != nil {
		return zero, err
	}
	i := collectionAt(s, path)
	var c collectionRecord
	refresh := false
	capacityBlocked := false
	if i < 0 {
		if exists || s.Creating != nil {
			return zero, ErrUnsafe
		}
		for _, e := range s.Entries {
			if !disjoint(path, e.RootPath) {
				return zero, ErrUnsafe
			}
		}
		for _, e := range s.Collections {
			if !disjoint(path, e.Path) {
				return zero, ErrUnsafe
			}
		}
		if _, e := ObserveRoot(path); !errors.Is(e, unix.ENOENT) {
			return zero, ErrUnsafe
		}
		id, e := history.AllocateUUID()
		if e != nil {
			return zero, e
		}
		c = collectionRecord{ID: uuidText(id), Path: path, Parent: rootRecord(h.WorkspaceParentID), Repository: catalog.Repository.RepositoryID, Name: catalog.Repository.Name, Principal: h.Profile.PrincipalID, Authority: authority, Profile: h.ProfileName, Pins: pins}
		s.Collections = append(s.Collections, c)
		sort.Slice(s.Collections, func(i, j int) bool { return s.Collections[i].Path < s.Collections[j].Path })
		i = collectionAt(s, path)
	} else {
		c = s.Collections[i]
		if !exists || c.ID != prior.ID || c.Repository != catalog.Repository.RepositoryID || c.Authority != original || !h.Profile.AllowsOriginal(c.Authority) {
			return zero, ErrUnsafe
		}
		// Old plan and latest observed complete catalog are distinct.
		// A prior stale record without a watermark cannot prove monotonicity.
		if c.RefreshRequired && c.Observed == nil && !c.CatalogBlocked {
			return collectionResult(c), history.ErrIntegrity
		}
		if _, err = comparePins(c.latestPins(), pins); err != nil {
			return collectionResult(c), err
		}
		refresh, err = comparePins(c.Pins, pins)
		if err != nil {
			return collectionResult(c), err
		}
		if c.CatalogBlocked {
			capacityBlocked = true
			refresh = true
		} else if c.Ready || explicitRefresh {
			c.Pins = pins
			c.Ready = false
			c.RefreshRequired = false
			c.Observed = nil
			refresh = false
		} else if refresh {
			c.Observed = pins
			c.RefreshRequired = true
		}
		s.Collections[i] = c
	}
	if capacityBlocked {
		// Existing blocked observation has no new plan. Continue only the
		// previously reserved pins so an interrupted registry registration
		// can finish, never claim the collection current.
		if err = publishCollection(reg, s, raw); err != nil {
			return zero, err
		}
	} else if err = publishCollectionPlan(reg, s, raw, recordLimit); err != nil {
		if !exists || !errors.Is(err, history.ErrLimit) {
			return zero, err
		}
		// We cannot retain the complete new watermark. Reserve this small
		// per-collection stop bit during every capacity admission and fail
		// closed until trusted offline disposition. Preserve the admitted
		// plan; if its registration is interrupted it can still finish.
		c = prior
		c.CatalogBlocked = true
		c.RefreshRequired = true
		s.Collections[i] = c
		if err = publishCollection(reg, s, raw); err != nil {
			return zero, err
		}
		if c.Ready {
			r := collectionResult(c)
			r.State = "STALE"
			return r, history.ErrLimit
		}
		capacityBlocked = true
		refresh = true
	}
	raw, err = reg.ReadRecord()
	if err != nil {
		return zero, err
	}
	parentID, err := createCollectionRoot(reg, s, raw, i, h)
	if err != nil {
		return collectionResult(c), err
	}
	c = s.Collections[i]
	// createCollectionRoot changes the shared slice; reopen protected state.
	s, _, err = loadRegistry(reg)
	if err != nil {
		return zero, err
	}
	c = s.Collections[i]
	reg.Close()
	r := collectionResult(c)
	r.RefreshRequired = refresh
	root, err := OpenRoot(c.Path, parentID)
	if err != nil {
		return r, err
	}
	defer root.Close()
	if err = checkCollectionChildren(c, root, false); err != nil {
		return r, err
	}
	childHost := h
	childHost.WorkspaceParent = c.Path
	childHost.WorkspaceParentID = parentID
	order, err := collectionOrder(h, c)
	if err != nil {
		return r, err
	}
	var observed map[string]memberObservation
	for _, i := range order {
		p := c.Pins[i]
		if err = ctx.Err(); err != nil {
			return r, err
		}
		target := filepath.Join(c.Path, p.Strand)
		// Existing READY exact pin can be skipped without network transfer.
		// Read the local verified observation to avoid claiming completeness of
		// altered live files or a pending workspace.
		// If a registry root/slot reservation is unfinished, the first
		// ordered member must resume it before a complete batch can be read.
		if observed == nil {
			observed, _ = observeCollectionMembers(ctx, h, c)
		}
		var o WorkspaceObservation
		var e error
		if observed != nil {
			v, ok := observed[p.Strand]
			if ok {
				o, e = v.Value, v.Err
			} else {
				e = ErrUnsafe
			}
		} else {
			o, e = ObserveWorkspace(ctx, h.RegistryPath, h.RegistryID, target)
		}
		if e == nil {
			r.Members[i].Current = o.Revision
			if o.Repository != c.Repository || o.Strand != p.Strand || o.Authority != original || o.Principal != c.Principal || o.Dirty || o.Phase != "READY" || o.PendingKey != nil {
				r.Members[i].State = "BLOCKED"
				return r, ErrUnsafe
			}
			if o.Revision == p.Revision && o.Sequence == p.Sequence {
				r.Skipped++
				r.Members[i].State = "READY"
				continue
			}
			local, _ := parseDecimal(o.Sequence)
			remote, _ := parseDecimal(p.Sequence)
			if local > remote || local == remote {
				r.Members[i].State = "BLOCKED"
				r.RefreshRequired = true
				return r, ErrUnsafe
			}
		}
		got, e := materialize(ctx, childHost, CheckoutSelection{Root: target, Repository: c.Repository, Strand: p.Strand, Revision: p.Revision})
		if e != nil {
			r.Members[i].State = "BLOCKED"
			return r, e
		}
		if got.Revision != p.Revision || decimalText(got.Sequence) != p.Sequence || got.Repository != c.Repository || got.Strand != p.Strand || got.Authority != original || got.Principal != c.Principal || got.Dirty != nil && *got.Dirty {
			return r, history.ErrIntegrity
		}
		r.Updated++
		r.Members[i].Current = got.Revision
		r.Members[i].State = "READY"
	}
	if err = checkCollectionChildren(c, root, true); err != nil {
		return r, err
	}
	// Re-evaluate every child against the actual final local state.
	final, err := observeCollectionMembers(ctx, h, c)
	if err != nil {
		return r, err
	}
	for i, p := range c.Pins {
		v, ok := final[p.Strand]
		o, e := v.Value, v.Err
		if !ok {
			r.Members[i].State = "BLOCKED"
			return r, ErrUnsafe
		}
		if e != nil || o.Repository != c.Repository || o.Strand != p.Strand || o.Authority != original || o.Principal != c.Principal || o.Revision != p.Revision || o.Sequence != p.Sequence || o.Phase != "READY" || o.Dirty || o.PendingKey != nil {
			r.Members[i].State = "BLOCKED"
			return r, ErrUnsafe
		}
	}
	finish, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		return r, err
	}
	defer finish.Close()
	s, raw, err = loadRegistry(finish)
	if err != nil {
		return r, err
	}
	i = collectionAt(s, path)
	if i < 0 || s.Collections[i].ID != c.ID || s.Collections[i].Ready {
		return r, ErrUnsafe
	}
	if err = root.Check(); err != nil {
		return r, err
	}
	s.Collections[i].Ready = true
	s.Collections[i].RefreshRequired = refresh || capacityBlocked
	if err = publishCollection(finish, s, raw); err != nil {
		return r, err
	}
	r.State = "READY"
	if capacityBlocked {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, history.ErrLimit
	}
	if refresh {
		r.State = "STALE"
		return r, ErrUnsafe
	}
	return r, nil
}

// CollectionStatus is a local-only verified completeness check. READY means
// exact captured pins, not an assertion about present remote heads.
func CollectionStatus(ctx context.Context, regPath string, regID RootIdentity, path string) (CollectionResult, bool, error) {
	h := CheckoutHost{RegistryPath: regPath, RegistryID: regID}
	c, found, err := readCollection(h, path)
	if err != nil || !found {
		return CollectionResult{}, found, err
	}
	unlock, err := lockCollectionCoordinator(h)
	if err != nil {
		return collectionResult(c), true, err
	}
	defer unlock()
	c, found, err = readCollection(h, path)
	if err != nil || !found {
		return CollectionResult{}, found, err
	}
	r := collectionResult(c)
	if c.Root == nil {
		return r, true, ErrUnsafe
	}
	id, err := collectionRoot(c)
	if err != nil {
		return r, true, err
	}
	root, err := OpenRoot(c.Path, id)
	if err != nil {
		return r, true, err
	}
	defer root.Close()
	if err = checkCollectionChildren(c, root, c.Ready); err != nil {
		return r, true, err
	}
	observed, err := observeCollectionMembers(ctx, h, c)
	if err != nil {
		return r, true, err
	}
	for i, p := range c.Pins {
		v, ok := observed[p.Strand]
		o, e := v.Value, v.Err
		if !ok {
			r.Members[i].State = "BLOCKED"
			return r, true, ErrUnsafe
		}
		if e != nil {
			r.Members[i].State = "BLOCKED"
			return r, true, e
		}
		r.Members[i].Current = o.Revision
		if o.Repository != c.Repository || o.Strand != p.Strand || o.Authority != c.Authority || o.Principal != c.Principal || o.Revision != p.Revision || o.Sequence != p.Sequence || o.Dirty || o.Phase != "READY" || o.PendingKey != nil {
			r.Members[i].State = "BLOCKED"
			return r, true, ErrUnsafe
		}
		r.Members[i].State = "READY"
	}
	if !c.Ready {
		return r, true, ErrUnsafe
	}
	if c.CatalogBlocked {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, true, history.ErrLimit
	}
	if c.RefreshRequired {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, true, ErrUnsafe
	}
	r.State = "READY"
	return r, true, nil
}

// Incomplete registry reservation is global to the existing Strand
// registration machinery. Resume that member before inspecting siblings.
func collectionOrder(h CheckoutHost, c collectionRecord) ([]int, error) {
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, false)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	s, _, err := loadRegistry(reg)
	if err != nil {
		return nil, err
	}
	first := ""
	if s.Creating != nil {
		first = s.Creating.Path
	}
	for _, e := range s.Entries {
		if e.Slot == nil {
			if first != "" && first != e.RootPath {
				return nil, ErrUnsafe
			}
			first = e.RootPath
		}
	}
	order := make([]int, 0, len(c.Pins))
	initial := -1
	if first != "" {
		if !c.member(first) {
			return nil, ErrUnsafe
		}
		for i, p := range c.Pins {
			if filepath.Base(first) == p.Strand {
				initial = i
				order = append(order, i)
				break
			}
		}
	}
	for i := range c.Pins {
		if i != initial {
			order = append(order, i)
		}
	}
	return order, nil
}
func canRefreshCollection(ctx context.Context, h CheckoutHost, c collectionRecord) error {
	if c.Root == nil {
		return ErrUnsafe
	}
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, false)
	if err != nil {
		return err
	}
	s, _, err := loadRegistry(reg)
	reg.Close()
	if err != nil {
		return err
	}
	if s.Creating != nil {
		return ErrUnsafe
	}
	for _, e := range s.Entries {
		if !c.member(e.RootPath) {
			continue
		}
		if e.Slot == nil {
			return ErrUnsafe
		}
		o, e2 := ObserveWorkspace(ctx, h.RegistryPath, h.RegistryID, e.RootPath)
		if e2 != nil || o.Repository != c.Repository || o.Strand != filepath.Base(e.RootPath) || o.Authority != c.Authority || o.Principal != c.Principal || o.Dirty || o.Phase != "READY" || o.PendingKey != nil {
			return ErrUnsafe
		}
	}
	return nil
}

type memberObservation struct {
	Value WorkspaceObservation
	Err   error
}

func observeCollectionMembers(ctx context.Context, h CheckoutHost, c collectionRecord) (map[string]memberObservation, error) {
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, false)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	s, _, err := loadRegistry(reg)
	if err != nil {
		return nil, err
	}
	slots, err := registrySlots(reg, s)
	if err != nil {
		return nil, err
	}
	defer slots.Close()
	result := map[string]memberObservation{}
	for _, e := range s.Entries {
		if !c.member(e.RootPath) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o, err := observeRegistered(ctx, slots, e)
		// Keep only the bounded summary; individual change lists are unnecessary.
		o.Changes = nil
		o.Expansion = nil
		o.Latest = nil
		result[filepath.Base(e.RootPath)] = memberObservation{o, err}
	}
	return result, nil
}
