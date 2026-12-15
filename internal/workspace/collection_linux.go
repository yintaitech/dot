//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sort"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"

	"github.com/yintaitech/dot/internal/wire"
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
		c.Ready && c.Root == nil || c.CatalogBlocked && !c.RefreshRequired || c.Pins == nil || len(c.Pins) > wire.MaxRepositoryCatalogRows {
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
	if pins == nil || len(pins) > wire.MaxRepositoryCatalogRows {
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
	ctx := context.Background()
	reg, err := openRegistryV2(ctx, regPath, regID)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	c, err := reg.collection(ctx, filepath.Dir(path))
	if err != nil || c.Plan == nil || c.Record.Profile != profile {
		return zero, ErrUnsafe
	}
	strand, err := registryUUID(filepath.Base(path))
	if err != nil {
		return zero, err
	}
	var found int
	err = reg.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_member m JOIN catalog_generation g ON g.id=m.generation WHERE m.generation=? AND m.strand=? AND g.sealed=1)", c.Plan, strand).Scan(&found)
	if err != nil || found != 1 {
		return zero, ErrUnsafe
	}
	return collectionRoot(c.Record)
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
	BatchSessions   int                `json:"batch_sessions,omitempty"`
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

func readCollection(h CheckoutHost, path string) (collectionRecord, bool, error) {
	ctx := context.Background()
	reg, err := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if err != nil {
		return collectionRecord{}, false, err
	}
	defer reg.Close()
	c, err := reg.collection(ctx, path)
	if errors.Is(err, sql.ErrNoRows) {
		return collectionRecord{}, false, nil
	}
	if err != nil {
		return collectionRecord{}, false, err
	}
	return c.Record, true, nil
}

func CollectionProfile(regPath string, regID RootIdentity, path string) (string, bool, error) {
	c, found, err := readCollection(CheckoutHost{RegistryPath: regPath, RegistryID: regID}, path)
	return c.Profile, found, err
}

func checkCollectionChildren(c collectionRecord, r *Root, complete bool) error {
	names, err := r.listBounded(".", wire.MaxRepositoryCatalogRows, wire.MaxRepositoryCatalogRows)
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
	return syncCollectionV2Mode(ctx, h, path, repo, name, clone, collectionCatalog, CheckoutInitial, registrydb.MaxClaims, true, restart...)
}

type fetchCollection func(context.Context, CheckoutHost, string, string, string) (wire.CatalogResult, error)
type materializeMember func(context.Context, CheckoutHost, CheckoutSelection) (CheckoutResult, error)

func syncCollection(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, restart ...bool) (CollectionResult, error) {
	return syncCollectionV2(ctx, h, path, repo, name, clone, fetch, materialize, restart...)
}

// CollectionStatus is a local-only verified completeness check. READY means
// exact captured pins, not an assertion about present remote heads.
func CollectionStatus(ctx context.Context, regPath string, regID RootIdentity, path string) (CollectionResult, bool, error) {
	return collectionStatusV2(ctx, regPath, regID, path)
}
