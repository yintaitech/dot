//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

func (v *registryV2) collectionLock(path string) (func(), error) {
	if !validAbsolute(path) {
		return nil, ErrUnsafe
	}
	return v.registryLockKey("collection-" + digestText([]byte(path)))
}

func v2ObserveMember(ctx context.Context, v *registryV2, path string) (WorkspaceObservation, error) {
	defer e4metrics.Start("collection_local_observe").Done()
	var zero WorkspaceObservation
	r, found, e := v.lookup(ctx, path, false)
	if e != nil || !found || r.Slot == nil {
		return zero, ErrUnsafe
	}
	slots, e := openChild(v.root, "workspaces")
	if e != nil {
		return zero, e
	}
	defer slots.Close()
	o, e := observeRegistered(ctx, slots, r.registration, r.Scope)
	if e != nil {
		return zero, e
	}
	if o.Repository != r.Scope.Repository || o.Strand != r.Scope.Strand || o.Authority != r.Scope.Authority || o.Principal != r.Scope.Principal {
		return zero, ErrUnsafe
	}
	return o, nil
}
func canRefreshV2(ctx context.Context, v *registryV2, c collectionRecord) error {
	if c.Root == nil {
		return ErrUnsafe
	}
	for _, pin := range c.Pins {
		path := filepath.Join(c.Path, pin.Strand)
		claim, e := v.db.Claim(ctx, path)
		if e != nil {
			return e
		}
		if claim.Phase == "RESERVED" {
			continue
		}
		if claim.Phase != "REGISTERED" {
			return ErrUnsafe
		}
		o, e := v2ObserveMember(ctx, v, path)
		if e != nil || o.Repository != c.Repository || o.Strand != pin.Strand || o.Authority != c.Authority || o.Principal != c.Principal || o.Dirty || o.Phase != "READY" || o.PendingKey != nil {
			return ErrUnsafe
		}
	}
	return nil
}

func syncCollectionV2(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, restart ...bool) (CollectionResult, error) {
	return syncCollectionV2WithLimit(ctx, h, path, repo, name, clone, fetch, materialize, registrydb.MaxClaims, restart...)
}
func syncCollectionV2WithLimit(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, limit int, restart ...bool) (CollectionResult, error) {
	return syncCollectionV2Mode(ctx, h, path, repo, name, clone, fetch, materialize, limit, false, restart...)
}
func syncCollectionV2Mode(ctx context.Context, h CheckoutHost, path, repo, name string, clone bool, fetch fetchCollection, materialize materializeMember, limit int, batch bool, restart ...bool) (CollectionResult, error) {
	var zero CollectionResult
	if fetch == nil || materialize == nil || !validAbsolute(path) || filepath.Dir(path) != h.WorkspaceParent || history.ValidatePath(filepath.Base(path)) != nil || len(restart) > 1 || clone && len(restart) == 1 && restart[0] {
		return zero, store.ErrInvalidInput
	}
	v, e := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if e != nil {
		return zero, e
	}
	defer v.Close()
	unlock, e := v.collectionLock(path)
	if e != nil {
		return zero, e
	}
	defer unlock()
	if e = retirePendingV2Observations(ctx, v, path); e != nil {
		return zero, e
	}
	parent, e := OpenRoot(h.WorkspaceParent, h.WorkspaceParentID)
	if e != nil {
		return zero, e
	}
	defer parent.Close()
	if parent.id.Device != v.root.id.Device || parent.id.Mount != v.root.id.Mount || !disjoint(v.root.path, parent.path) || !disjoint(h.StageDir, parent.path) {
		return zero, ErrUnsafe
	}
	authority, e := h.Profile.Binding()
	if e != nil {
		return zero, e
	}
	original := authority
	prior, e := v.readCollectionPins(ctx, path)
	exists := e == nil
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return zero, e
	}
	explicitRefresh := len(restart) == 1 && restart[0]
	if exists {
		c := prior.Record
		if !h.Profile.AllowsOriginal(c.Authority) || c.Principal != h.Profile.PrincipalID || c.Profile != h.ProfileName || clone && (repo != "" && repo != c.Repository || name != "" && name != c.Name) {
			return zero, ErrUnsafe
		}
		original = c.Authority
		repo = c.Repository
		name = ""
		if explicitRefresh && !c.CatalogBlocked {
			if e = canRefreshV2(ctx, v, c); e != nil {
				return collectionResult(c), e
			}
		}
	} else if !clone {
		return zero, store.ErrInvalidInput
	}
	var selected v2Collection
	if exists && prior.Record.CatalogBlocked {
		selected = prior
	} else {
		marker, me := v.db.Observation(ctx, path)
		fresh := errors.Is(me, sql.ErrNoRows)
		if me != nil && !fresh {
			return zero, me
		}
		scope := v2ObservationScope{Path: path, Parent: rootRecord(parent.id), Repo: repo, Name: name, Authority: authority, Original: original, Principal: h.Profile.PrincipalID, Profile: h.ProfileName}
		if fresh {
			if prior.Plan != nil {
				scope.Plan, e = v2AttemptText(prior.Plan)
				if e != nil {
					return zero, e
				}
			}
			if prior.Observed != nil {
				scope.Observed, e = v2AttemptText(prior.Observed)
				if e != nil {
					return zero, e
				}
			}
			if !exists {
				// Reject conflicting namespace before any remote observation.
				if e = v.db.Write(ctx, func(tx *sql.Tx) error { return registryPathFree(ctx, tx, path, nil) }); e != nil {
					return zero, e
				}
				if _, e = ObserveRoot(path); !errors.Is(e, unix.ENOENT) {
					return zero, ErrUnsafe
				}
			}
			marker, e = beginV2Observation(ctx, v, scope)
			if e != nil {
				return zero, e
			}
			catalog, fetchErr := fetch(ctx, h, authority, repo, name)
			if fetchErr != nil {
				// The same live call returned no complete response and has never
				// staged any bytes. A crash makes this knowledge ambiguous; in that
				// case the durable marker is retained on restart instead.
				clearErr := v.db.Write(ctx, func(tx *sql.Tx) error {
					result, e := tx.ExecContext(ctx, "DELETE FROM catalog_observation WHERE path=? AND attempt=? AND source_count IS NULL", path, marker.Attempt)
					if e != nil {
						return e
					}
					n, e := result.RowsAffected()
					if e != nil || n != 1 {
						return ErrUnsafe
					}
					return nil
				})
				if clearErr != nil {
					return zero, clearErr
				}
				return zero, fetchErr
			}
			if e = sealV2Observation(v, marker, scope, catalog); e != nil {
				return zero, e
			}
		} else {
			// Never replace an unresolved source with a fresh network catalogue.
			if e = decodeStrictJSON(marker.Scope, &scope); e != nil || !scope.valid() || scope.Path != path || scope.Parent != rootRecord(parent.id) || scope.Principal != h.Profile.PrincipalID || scope.Profile != h.ProfileName || !h.Profile.AllowsOriginal(scope.Authority) || !h.Profile.AllowsOriginal(scope.Original) {
				return zero, ErrUnsafe
			}
			if exists {
				if scope.Original != original {
					return zero, ErrUnsafe
				}
			} else {
				// A first clone can crash after sealing but before creating
				// its collection record. Its original binding comes only
				// from the exact verified marker, not the current successor.
				// Initial observations cannot have a prior plan/watermark.
				if scope.Original != scope.Authority || scope.Plan != "" || scope.Observed != "" {
					return zero, ErrUnsafe
				}
				original = scope.Original
			}
		}
		catalog, digest, e := loadV2Observation(ctx, v, marker)
		if e != nil {
			return zero, e
		}
		if catalog.Repository == nil || repo != "" && catalog.Repository.RepositoryID != repo || name != "" && catalog.Repository.Name != name {
			return zero, ErrUnsafe
		}
		c, e := prepareCollectionV2(ctx, v, marker, scope, catalog)
		if e != nil {
			return zero, e
		}
		if e = stageCollectionV2(ctx, v, marker, c, catalogPins(catalog), digest); e != nil {
			return zero, e
		}
		selected, e = publishCollectionV2(ctx, v, marker, c, explicitRefresh, limit)
		if e != nil {
			if errors.Is(e, history.ErrIntegrity) {
				_ = retireV2Observation(ctx, v, marker)
			}
			return zero, e
		}
		// The canonical sealed member rows are now authoritative local
		// catalogue evidence. Retire the exact unreferenced spool and
		// any old, unselected immutable generation, never workspace data.
		if e = retireV2Observation(ctx, v, marker); e != nil {
			return zero, e
		}
		if e = gcV2Catalog(ctx, v, selected); e != nil {
			return zero, e
		}
		selected, e = v.readCollectionPins(ctx, path)
		if e != nil {
			return zero, e
		}
	}
	c := selected.Record
	r := collectionResult(c)
	if selected.Plan == nil {
		r.State = "STALE"
		return r, history.ErrLimit
	}
	parentID, e := createCollectionRootV2(ctx, v, selected, h)
	if e != nil {
		return r, e
	}
	selected, e = v.readCollectionPins(ctx, path)
	if e != nil {
		return r, e
	}
	c = selected.Record
	root, e := OpenRoot(c.Path, parentID)
	if e != nil {
		return r, e
	}
	defer root.Close()
	if e = checkCollectionChildren(c, root, false); e != nil {
		return r, e
	}
	childHost := h
	childHost.WorkspaceParent = c.Path
	childHost.WorkspaceParentID = parentID
	if batch {
		if e = materializeCollectionBatches(ctx, v, childHost, c, selected.Plan, &r, materialize); e != nil {
			return r, e
		}
	} else {
		for i, p := range c.Pins {
			if e = ctx.Err(); e != nil {
				return r, e
			}
			target := filepath.Join(c.Path, p.Strand)
			o, oe := v2ObserveMember(ctx, v, target)
			if oe == nil {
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
				if local >= remote {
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
	}
	if e = checkCollectionChildren(c, root, true); e != nil {
		return r, e
	}
	for i, p := range c.Pins {
		o, e := v2ObserveMember(ctx, v, filepath.Join(c.Path, p.Strand))
		if e != nil || o.Repository != c.Repository || o.Strand != p.Strand || o.Authority != original || o.Principal != c.Principal || o.Revision != p.Revision || o.Sequence != p.Sequence || o.Phase != "READY" || o.Dirty || o.PendingKey != nil {
			r.Members[i].State = "BLOCKED"
			return r, ErrUnsafe
		}
	}
	e = v.db.Write(ctx, func(tx *sql.Tx) error {
		current, e := collectionV2In(ctx, tx, path)
		if e != nil || current.Record.ID != c.ID || !bytes.Equal(current.Plan, selected.Plan) || !bytes.Equal(current.Observed, selected.Observed) {
			return ErrUnsafe
		}
		if _, e = registrydb.ReadObservation(ctx, tx, path); !errors.Is(e, sql.ErrNoRows) {
			return ErrUnsafe
		}
		if e = root.Check(); e != nil {
			return e
		}
		current.Record.Ready = true
		return updateV2Collection(ctx, tx, current)
	})
	if e != nil {
		return r, e
	}
	r.State = "READY"
	if c.CatalogBlocked {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, history.ErrLimit
	}
	if c.RefreshRequired {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, ErrUnsafe
	}
	return r, nil
}

func collectionStatusV2(ctx context.Context, regPath string, regID RootIdentity, path string) (CollectionResult, bool, error) {
	var zero CollectionResult
	v, e := openRegistryV2(ctx, regPath, regID)
	if e != nil {
		return zero, false, e
	}
	defer v.Close()
	if _, e = v.collection(ctx, path); errors.Is(e, sql.ErrNoRows) {
		return zero, false, nil
	} else if e != nil {
		return zero, false, e
	}
	unlock, e := v.collectionLock(path)
	if e != nil {
		return zero, false, e
	}
	defer unlock()
	c, e := v.readCollectionPins(ctx, path)
	if errors.Is(e, sql.ErrNoRows) {
		return zero, false, nil
	}
	if e != nil {
		return zero, false, e
	}
	r := collectionResult(c.Record)
	if _, e = v.db.Observation(ctx, path); !errors.Is(e, sql.ErrNoRows) {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, true, ErrUnsafe
	}
	if c.Plan == nil || c.Record.Root == nil {
		return r, true, ErrUnsafe
	}
	id, e := collectionRoot(c.Record)
	if e != nil {
		return r, true, e
	}
	root, e := OpenRoot(path, id)
	if e != nil {
		return r, true, e
	}
	defer root.Close()
	if e = checkCollectionChildren(c.Record, root, c.Record.Ready); e != nil {
		return r, true, e
	}
	for i, p := range c.Record.Pins {
		o, e := v2ObserveMember(ctx, v, filepath.Join(path, p.Strand))
		if e != nil || o.Repository != c.Record.Repository || o.Strand != p.Strand || o.Authority != c.Record.Authority || o.Principal != c.Record.Principal || o.Revision != p.Revision || o.Sequence != p.Sequence || o.Phase != "READY" || o.Dirty || o.PendingKey != nil {
			r.Members[i].State = "BLOCKED"
			return r, true, ErrUnsafe
		}
		r.Members[i].Current = o.Revision
		r.Members[i].State = "READY"
	}
	if !c.Record.Ready {
		return r, true, ErrUnsafe
	}
	if c.Record.CatalogBlocked {
		r.State = "STALE"
		r.RefreshRequired = true
		return r, true, history.ErrLimit
	}
	if c.Record.RefreshRequired {
		r.State = "STALE"
		return r, true, ErrUnsafe
	}
	r.State = "READY"
	return r, true, nil
}
