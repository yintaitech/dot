//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"golang.org/x/sys/unix"
)

// An admitted collection member already owns an exact path and workspace
// identity; starting it consumes no additional quota.
type v2ReservedPin struct {
	Scope v2Scope       `json:"scope"`
	Pin   collectionPin `json:"pin"`
}

func scopeForCheckout(h CheckoutHost, q CheckoutSelection, authority string) v2Scope {
	return v2Scope{q.Repository, q.Strand, h.Profile.PrincipalID, authority, h.ProfileName}
}
func creationScope(r rootCreation) v2Scope {
	return v2Scope{r.Repository, r.Strand, r.Principal, r.Authority, r.Profile}
}
func decodeV2Creation(c registrydb.Claim) (rootCreation, error) {
	var r rootCreation
	e := decodeStrictJSON(c.Body, &r)
	if e != nil || c.Phase != "CREATING" || !r.valid() || r.Path != c.Path {
		return r, ErrUnsafe
	}
	id, e := registryUUID(r.Workspace)
	if e != nil || !bytes.Equal(id, c.Workspace) {
		return r, ErrUnsafe
	}
	return r, nil
}

func v2CheckoutParent(v *registryV2, h CheckoutHost, q CheckoutSelection) (*Root, error) {
	if !validAbsolute(h.WorkspaceParent) || filepath.Dir(q.Root) != h.WorkspaceParent || !disjoint(v.root.path, h.WorkspaceParent) || !disjoint(h.StageDir, h.WorkspaceParent) {
		return nil, ErrUnsafe
	}
	id, e := ObserveRoot(h.WorkspaceParent)
	if e != nil || id != h.WorkspaceParentID || id.Device != v.root.id.Device || id.Mount != v.root.id.Mount {
		return nil, ErrUnsafe
	}
	return OpenRoot(h.WorkspaceParent, id)
}

// openV2CheckoutRoot preserves the original checkout no-replace rename
// protocol while making the reservation and lock local to one workspace.
func openV2CheckoutRoot(ctx context.Context, v *registryV2, h CheckoutHost, q CheckoutSelection, authority string) (*Root, error) {
	if v.check() != nil {
		return nil, ErrUnsafe
	}
	scope := scopeForCheckout(h, q, authority)
	if !scope.valid() {
		return nil, ErrUnsafe
	}
	c, e := v.db.Claim(ctx, q.Root)
	if e == nil && (c.Phase == "REGISTERED" || c.Phase == "INITIALIZING") {
		r, e := decodeV2Registration(c)
		if e != nil || r.Scope.Repository != scope.Repository || r.Scope.Strand != scope.Strand || r.Scope.Principal != scope.Principal || r.Scope.Profile != scope.Profile || !h.Profile.AllowsOriginal(r.Scope.Authority) {
			return nil, ErrUnsafe
		}
		id, e := ObserveRoot(q.Root)
		if e != nil || rootRecord(id) != r.Root {
			return nil, ErrUnsafe
		}
		return OpenRoot(q.Root, id)
	}
	missing := errors.Is(e, sql.ErrNoRows)
	if e != nil && !missing {
		return nil, e
	}
	if missing {
		id, e := ObserveRoot(q.Root)
		if e == nil {
			return OpenRoot(q.Root, id)
		} // no adoption until separate empty-root admission.
		if !errors.Is(e, unix.ENOENT) {
			return nil, e
		}
	}
	parent, e := v2CheckoutParent(v, h, q)
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	if missing || c.Phase == "RESERVED" {
		var workspace string
		if missing {
			id, e := history.AllocateUUID()
			if e != nil {
				return nil, e
			}
			workspace = uuidText(id)
		} else {
			var reserved v2ReservedPin
			if e := decodeStrictJSON(c.Body, &reserved); e != nil || reserved.Scope != scope || reserved.Pin.Strand != q.Strand || reserved.Pin.Revision != q.Revision || len(c.Workspace) != 16 {
				return nil, ErrUnsafe
			}
			var id history.UUID
			copy(id[:], c.Workspace)
			workspace = uuidText(id)
		}
		r := rootCreation{Workspace: workspace, Path: q.Root, Parent: rootRecord(parent.id), Repository: q.Repository, Strand: q.Strand, Revision: q.Revision, Principal: scope.Principal, Authority: scope.Authority, Profile: scope.Profile}
		if !r.valid() {
			return nil, ErrUnsafe
		}
		id, e := registryUUID(r.Workspace)
		if e != nil {
			return nil, e
		}
		body, e := json.Marshal(r)
		if e != nil {
			return nil, e
		}
		e = v.db.Write(ctx, func(tx *sql.Tx) error {
			if e := v.check(); e != nil {
				return e
			}
			if e := parent.Check(); e != nil {
				return e
			}
			probe, e := rootIfExists(parent, filepath.Base(q.Root))
			if e != nil {
				return e
			}
			if probe != nil {
				probe.Close()
				return ErrUnsafe
			}
			if missing {
				if e := v.preflight(65536, 12); e != nil {
					return e
				}
				if e := registryPathFree(ctx, tx, q.Root, nil); e != nil {
					return e
				}
				e := registrydb.ReserveClaims(ctx, tx, []registrydb.Claim{{Path: q.Root, Workspace: id, Phase: "CREATING", Body: body}})
				if errors.Is(e, registrydb.ErrLimit) {
					return history.ErrLimit
				}
				return e
			}
			actual, e := registrydb.ClaimsIn(ctx, tx, q.Root)
			if e != nil || !bytes.Equal(actual.Body, c.Body) || !bytes.Equal(actual.Workspace, id) {
				return ErrUnsafe
			}
			return registrydb.ConvertClaim(ctx, tx, q.Root, id, "RESERVED", "CREATING", body)
		})
		if e != nil {
			return nil, e
		}
		v.completedStep("admitted")
		c, e = v.db.Claim(ctx, q.Root)
		if e != nil {
			return nil, e
		}
	}
	r, e := decodeV2Creation(c)
	if e != nil || r.Parent != rootRecord(parent.id) || creationScope(r) != scope || r.Revision != q.Revision {
		return nil, ErrUnsafe
	}
	unlock, e := v.claimLock(r.Workspace)
	if e != nil {
		return nil, e
	}
	defer unlock()
	c, e = v.db.Claim(ctx, q.Root)
	if e != nil {
		return nil, e
	}
	r, e = decodeV2Creation(c)
	if e != nil || r.Parent != rootRecord(parent.id) || creationScope(r) != scope || r.Revision != q.Revision {
		return nil, ErrUnsafe
	}
	temp := "root-" + r.Workspace
	staged, e := rootIfExists(v.root, temp)
	if e != nil {
		return nil, e
	}
	if staged != nil {
		defer staged.Close()
	}
	name := filepath.Base(q.Root)
	live, e := rootIfExists(parent, name)
	if e != nil {
		return nil, e
	}
	if live != nil {
		defer live.Close()
	}
	if staged != nil && live != nil {
		return nil, ErrUnsafe
	}
	if r.Staged == nil {
		if live != nil {
			return nil, ErrUnsafe
		}
		if staged == nil {
			staged, e = mkdirGeneration(v.root, temp)
			if e != nil {
				return nil, e
			}
			defer staged.Close()
		}
		if _, e = staged.List(".", 0); e != nil {
			return nil, e
		}
		if e = syncDir(staged); e != nil {
			return nil, e
		}
		if e = syncDir(v.root); e != nil {
			return nil, e
		}
		id := rootRecord(staged.id)
		r.Staged = &id
		body, e := json.Marshal(r)
		if e != nil {
			return nil, e
		}
		e = v.db.Write(ctx, func(tx *sql.Tx) error {
			if e := bindRegistryPhysical(ctx, tx, q.Root, "staged", id); e != nil {
				return e
			}
			return registrydb.ConvertClaim(ctx, tx, q.Root, c.Workspace, "CREATING", "CREATING", body)
		})
		if e != nil {
			return nil, e
		}
		v.completedStep("staged")
	}
	if staged != nil {
		if rootRecord(staged.id) != *r.Staged {
			return nil, ErrUnsafe
		}
		if _, e = staged.List(".", 0); e != nil {
			return nil, e
		}
		if e = parent.Check(); e != nil {
			return nil, e
		}
		if e = v.check(); e != nil {
			return nil, e
		}
		if e = unix.Renameat2(v.root.fd, temp, parent.fd, name, unix.RENAME_NOREPLACE); e != nil {
			return nil, e
		}
		live, e = openChild(parent, name)
		if e != nil {
			return nil, e
		}
		defer live.Close()
	}
	if live == nil || rootRecord(live.id) != *r.Staged {
		return nil, ErrUnsafe
	}
	if _, e = live.List(".", 0); e != nil {
		return nil, e
	}
	for _, dir := range []*Root{live, parent, v.root} {
		if e = syncDir(dir); e != nil {
			return nil, e
		}
	}
	v.completedStep("renamed")
	initial := stateRecord{Version: 1, Workspace: r.Workspace, RootPath: r.Path, Root: rootRecord(live.id), Repository: r.Repository, Strand: r.Strand, Principal: r.Principal, Authority: r.Authority, Profile: r.Profile, Phase: "INITIALIZING", Carry: []string{}}
	if _, e = encodeState(initial); e != nil {
		return nil, e
	}
	body, e := json.Marshal(v2Registration{registration: registration{Workspace: r.Workspace, RootPath: r.Path, Root: initial.Root, Initial: &initial}, Scope: scope, RequestedRevision: &r.Revision})
	if e != nil {
		return nil, e
	}
	e = v.db.Write(ctx, func(tx *sql.Tx) error {
		// Same physical identity moves from staged to root in the transaction.
		result, e := tx.ExecContext(ctx, "UPDATE physical_binding SET kind='root' WHERE path=? AND kind='staged' AND device=? AND inode=? AND mount=?", r.Path, initial.Root.Device, initial.Root.Inode, initial.Root.Mount)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return ErrUnsafe
		}
		return registrydb.ConvertClaim(ctx, tx, r.Path, c.Workspace, "CREATING", "INITIALIZING", body)
	})
	if e != nil {
		return nil, e
	}
	v.completedStep("initializing")
	if _, e = finishV2Registration(ctx, v, live, initial); e != nil {
		return nil, e
	}
	v.completedStep("registered")
	return OpenRoot(live.path, live.id)
}
