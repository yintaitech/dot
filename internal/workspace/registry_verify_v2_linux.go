//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/registrydb"
	"golang.org/x/sys/unix"
)

// Explicit full verification of local metadata and exact physical anchors.
// Host must quiesce writers. No claim is made that the selected remote
// snapshots themselves are current, or that an unfinished claim is READY.
func verifyV2Associations(ctx context.Context, v *registryV2) error {
	if e := v.db.Verify(ctx); e != nil {
		return e
	}
	slots, e := openChild(v.root, "workspaces")
	if e != nil {
		return e
	}
	defer slots.Close()
	names, e := slots.listBounded(".", registrydb.MaxClaims, registrydb.MaxClaims)
	if e != nil {
		return e
	}
	for _, name := range names {
		id, e := registryUUID(name)
		if e != nil {
			return e
		}
		var phase string
		e = v.db.QueryRow(ctx, "SELECT phase FROM claim WHERE workspace=?", id).Scan(&phase)
		if e != nil || phase != "INITIALIZING" && phase != "REGISTERED" {
			return ErrUnsafe
		}
		slot, e := openChild(slots, name)
		if e != nil {
			return e
		}
		slot.Close()
	}
	after := ""
	for {
		rows, e := v.db.Query(ctx, "SELECT path,workspace,collection_id,strand,phase,body FROM claim WHERE path>? ORDER BY path LIMIT 256", after)
		if e != nil {
			return e
		}
		batch := []registrydb.Claim{}
		for rows.Next() {
			var c registrydb.Claim
			if e = rows.Scan(&c.Path, &c.Workspace, &c.Collection, &c.Strand, &c.Phase, &c.Body); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, c)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if len(batch) == 0 {
			break
		}
		for _, claim := range batch {
			after = claim.Path
			if !validAbsolute(claim.Path) {
				return ErrUnsafe
			}
			switch claim.Phase {
			case "RESERVED":
				var pin v2ReservedPin
				if len(claim.Collection) != 16 || decodeStrictJSON(claim.Body, &pin) != nil || !pin.Scope.valid() || pin.Pin.Strand != pin.Scope.Strand || filepath.Base(claim.Path) != pin.Pin.Strand {
					return ErrUnsafe
				}
				if _, e = ObserveRoot(claim.Path); !errors.Is(e, unix.ENOENT) {
					return ErrUnsafe
				}
			case "CREATING":
				r, e := decodeV2Creation(claim)
				if e != nil {
					return e
				}
				if r.Staged != nil {
					if e = v.verifyPhysical(ctx, r.Path, "staged", *r.Staged); e != nil {
						return e
					}
					// Either the exact staged inode or exact renamed live inode exists,
					// never two or neither; no arbitrary directory is adopted.
					stage, se := rootIfExists(v.root, "root-"+r.Workspace)
					if se != nil {
						return se
					}
					live, le := ObserveRoot(r.Path)
					if stage != nil {
						ok := rootRecord(stage.id) == *r.Staged
						stage.Close()
						if !ok || !errors.Is(le, unix.ENOENT) {
							return ErrUnsafe
						}
					} else if le != nil || rootRecord(live) != *r.Staged {
						return ErrUnsafe
					}
				}
			case "INITIALIZING", "REGISTERED":
				r, e := decodeV2Registration(claim)
				if e != nil {
					return e
				}
				id, e := ObserveRoot(r.RootPath)
				if e != nil || rootRecord(id) != r.Root {
					return ErrUnsafe
				}
				if e = v.verifyPhysical(ctx, r.RootPath, "root", r.Root); e != nil {
					return e
				}
				if r.Slot != nil {
					live, e := OpenRoot(r.RootPath, id)
					if e != nil {
						return e
					}
					slot, _, e := openRegisteredV2Slot(ctx, v, live, false)
					live.Close()
					if e != nil {
						return e
					}
					slot.Close()
				}
			default:
				return ErrUnsafe
			}
		}
	}
	after = ""
	for {
		rows, e := v.db.Query(ctx, "SELECT path FROM collection WHERE path>? ORDER BY path LIMIT 256", after)
		if e != nil {
			return e
		}
		paths := []string{}
		for rows.Next() {
			var p string
			if e = rows.Scan(&p); e != nil {
				rows.Close()
				return e
			}
			paths = append(paths, p)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if len(paths) == 0 {
			break
		}
		for _, p := range paths {
			after = p
			c, e := v.readCollectionPins(ctx, p)
			if e != nil {
				return e
			}
			if c.Record.Root != nil {
				if e = v.verifyPhysical(ctx, p, "collection", *c.Record.Root); e != nil {
					return e
				}
				if _, e = collectionRoot(c.Record); e != nil {
					return e
				}
			}
			// Unresolved observations are visible but are not repaired by verify.
			if _, e = v.db.Observation(ctx, p); e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
		}
	}
	return v.check()
}
