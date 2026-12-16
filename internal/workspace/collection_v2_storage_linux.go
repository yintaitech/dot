//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type v2Collection struct {
	Record         collectionRecord
	Plan, Observed []byte
}

func collectionV2Body(c collectionRecord) ([]byte, error) {
	c.Pins = []collectionPin{}
	c.Observed = nil
	return json.Marshal(c)
}
func scanV2Collection(row interface{ Scan(...any) error }) (v2Collection, error) {
	var v v2Collection
	var id, body []byte
	var path string
	var blocked bool
	e := row.Scan(&id, &path, &body, &v.Plan, &v.Observed, &blocked)
	if e != nil {
		return v, e
	}
	c := &v.Record
	if e = decodeStrictJSON(body, c); e != nil || !c.valid() || len(c.Pins) != 0 || c.Observed != nil || c.Path != path || c.CatalogBlocked != blocked {
		return v, ErrUnsafe
	}
	canonical, e := collectionV2Body(*c)
	if e != nil || !bytes.Equal(canonical, body) {
		return v, ErrUnsafe
	}
	want, e := registryUUID(c.ID)
	if e != nil || !bytes.Equal(want, id) || v.Plan != nil && len(v.Plan) != 16 || v.Observed != nil && len(v.Observed) != 16 || c.Ready && v.Plan == nil {
		return v, ErrUnsafe
	}
	return v, nil
}

const collectionV2Select = "SELECT id,path,body,plan,observed,blocked FROM collection WHERE path=?"

func (v *registryV2) collection(ctx context.Context, path string) (v2Collection, error) {
	return scanV2Collection(v.db.QueryRow(ctx, collectionV2Select, path))
}
func collectionV2In(ctx context.Context, tx *sql.Tx, path string) (v2Collection, error) {
	return scanV2Collection(tx.QueryRowContext(ctx, collectionV2Select, path))
}
func updateV2Collection(ctx context.Context, tx *sql.Tx, v v2Collection) error {
	body, e := collectionV2Body(v.Record)
	if e != nil {
		return e
	}
	id, e := registryUUID(v.Record.ID)
	if e != nil {
		return e
	}
	r, e := tx.ExecContext(ctx, "UPDATE collection SET body=?,plan=?,observed=?,blocked=? WHERE path=? AND id=?", body, v.Plan, v.Observed, v.Record.CatalogBlocked, v.Record.Path, id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrUnsafe
	}
	return nil
}
func memberToPin(m registrydb.Member) (collectionPin, error) {
	var p collectionPin
	strand, e := v2AttemptText(m.Strand)
	if e != nil {
		return p, e
	}
	revision, e := v2AttemptText(m.Revision)
	if e != nil || m.Sequence < 0 {
		return p, ErrUnsafe
	}
	p = collectionPin{Strand: strand, Revision: revision, Sequence: decimalText(uint64(m.Sequence)), Name: m.Name}
	return p, nil
}
func pinToMember(p collectionPin) (registrydb.Member, error) {
	var m registrydb.Member
	strand, e := registryUUID(p.Strand)
	if e != nil {
		return m, e
	}
	rev, e := registryUUID(p.Revision)
	if e != nil {
		return m, e
	}
	seq, ok := parseDecimal(p.Sequence)
	if !ok || seq > history.MaxRevisions {
		return m, ErrUnsafe
	}
	return registrydb.Member{Strand: strand, Revision: rev, Sequence: int64(seq), Name: p.Name}, nil
}
func generationPinsV2(ctx context.Context, tx *sql.Tx, id, collection []byte, requireSealed bool) ([]collectionPin, error) {
	if id == nil {
		return []collectionPin{}, nil
	}
	g, e := registrydb.ReadGeneration(ctx, tx, id)
	if e != nil || !bytes.Equal(g.Collection, collection) || requireSealed && !g.Sealed {
		return nil, ErrUnsafe
	}
	pins := make([]collectionPin, 0, g.Count)
	e = registrydb.IterateMembers(ctx, tx, id, func(m registrydb.Member) error {
		p, e := memberToPin(m)
		if e != nil {
			return e
		}
		pins = append(pins, p)
		return nil
	})
	if e != nil {
		return nil, e
	}
	digest, e := pinsDigestV2(pins)
	if e != nil || len(pins) != g.Count || !bytes.Equal(digest, g.Digest) {
		return nil, ErrUnsafe
	}
	return pins, nil
}
func (v *registryV2) readCollectionPins(ctx context.Context, path string) (v2Collection, error) {
	var out v2Collection
	// A consistent snapshot across both selected generations. The bounded
	// local metadata scan never includes workspace assets or network IO.
	e := v.db.Read(ctx, func(tx *sql.Tx) error {
		c, e := collectionV2In(ctx, tx, path)
		if e != nil {
			return e
		}
		id, e := registryUUID(c.Record.ID)
		if e != nil {
			return e
		}
		c.Record.Pins, e = generationPinsV2(ctx, tx, c.Plan, id, true)
		if e != nil {
			return e
		}
		if c.Observed != nil && !bytes.Equal(c.Observed, c.Plan) {
			c.Record.Observed, e = generationPinsV2(ctx, tx, c.Observed, id, true)
			if e != nil {
				return e
			}
		}
		if c.Record.Observed != nil {
			changed, e := comparePins(c.Record.Pins, c.Record.Observed)
			if e != nil {
				return e
			}
			if !changed {
				c.Record.Observed = nil
			}
		}
		if !c.Record.valid() {
			return ErrUnsafe
		}
		out = c
		return nil
	})
	return out, e
}

// Establish the collection's path namespace before staging member rows.
// Pending observation must already contain a verified exact catalogue.
func prepareCollectionV2(ctx context.Context, v *registryV2, o registrydb.Observation, s v2ObservationScope, r wire.CatalogResult) (v2Collection, error) {
	var out v2Collection
	e := v.db.Write(ctx, func(tx *sql.Tx) error {
		marker, e := registrydb.ReadObservation(ctx, tx, o.Path)
		if e != nil || !bytes.Equal(marker.Attempt, o.Attempt) || !marker.Count.Valid {
			return ErrUnsafe
		}
		c, e := collectionV2In(ctx, tx, s.Path)
		if e == nil {
			if c.Record.Repository != r.Repository.RepositoryID || c.Record.Authority != s.Original || c.Record.Principal != s.Principal || c.Record.Profile != s.Profile || c.Record.Parent != s.Parent {
				return ErrUnsafe
			}
			plan, observed := "", ""
			if c.Plan != nil {
				plan, e = v2AttemptText(c.Plan)
				if e != nil {
					return e
				}
			}
			if c.Observed != nil {
				observed, e = v2AttemptText(c.Observed)
				if e != nil {
					return e
				}
			}
			if plan != s.Plan || observed != s.Observed {
				return ErrUnsafe
			}
			out = c
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) || s.Plan != "" || s.Observed != "" {
			return ErrUnsafe
		}
		if e = registryPathFreeExcept(ctx, tx, s.Path, nil, o.Attempt); e != nil {
			return e
		}
		if _, e = ObserveRoot(s.Path); !errors.Is(e, unix.ENOENT) {
			return ErrUnsafe
		}
		id, e := v2AttemptText(o.Attempt)
		if e != nil {
			return e
		}
		c.Record = collectionRecord{ID: id, Path: s.Path, Parent: s.Parent, Repository: r.Repository.RepositoryID, Name: r.Repository.Name, Authority: s.Original, Principal: s.Principal, Profile: s.Profile, Pins: []collectionPin{}}
		body, e := collectionV2Body(c.Record)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO collection(id,path,body,blocked) VALUES(?,?,?,0)", o.Attempt, s.Path, body); e != nil {
			return e
		}
		out = c
		return nil
	})
	return out, e
}

func stageCollectionV2(ctx context.Context, v *registryV2, o registrydb.Observation, c v2Collection, pins []collectionPin, digest []byte) error {
	id, e := registryUUID(c.Record.ID)
	if e != nil {
		return e
	}
	generation := registrydb.Generation{ID: o.Attempt, Collection: id, Count: len(pins), Digest: digest}
	if e = v.db.Write(ctx, func(tx *sql.Tx) error { return registrydb.BeginGeneration(ctx, tx, o.Path, generation) }); e != nil {
		return e
	}
	for from := 0; from < len(pins); from += 1000 {
		end := min(from+1000, len(pins))
		members := make([]registrydb.Member, 0, end-from)
		for _, p := range pins[from:end] {
			m, e := pinToMember(p)
			if e != nil {
				return e
			}
			members = append(members, m)
		}
		if e = v.db.Write(ctx, func(tx *sql.Tx) error { return registrydb.StageMembers(ctx, tx, o.Attempt, members) }); e != nil {
			return e
		}
		v.completedStep("catalog-chunk")
	}
	return nil
}

// Publication boundary: independently recompute staged pins and compare
// both prior watermarks, then reserve every missing member and change
// pointers/clear marker in ONE SQLite writer transaction.
func publishCollectionV2(ctx context.Context, v *registryV2, o registrydb.Observation, prior v2Collection, explicitRefresh bool, limit int) (v2Collection, error) {
	defer e4metrics.Start("collection_publish_total").Done()
	var hold e4metrics.Span
	defer func() { hold.Done() }()
	var out v2Collection
	anchor, e := observationRetirementAnchor(v, o)
	if e != nil {
		return out, e
	}
	regressed := false
	e = v.db.Write(ctx, func(tx *sql.Tx) error {
		// The test-only observer sees the beginning of the acquired writer.
		hold = e4metrics.Start("collection_publish_writer_hold_upper")
		v.completedStep("catalog-publish-write-acquired")
		c, e := collectionV2In(ctx, tx, o.Path)
		if e != nil || c.Record.ID != prior.Record.ID || !bytes.Equal(c.Plan, prior.Plan) || !bytes.Equal(c.Observed, prior.Observed) {
			return ErrUnsafe
		}
		marker, e := registrydb.ReadObservation(ctx, tx, o.Path)
		if e != nil || !marker.Count.Valid || !bytes.Equal(marker.Attempt, o.Attempt) {
			return ErrUnsafe
		}
		id, e := registryUUID(c.Record.ID)
		if e != nil {
			return e
		}
		pins, e := generationPinsV2(ctx, tx, o.Attempt, id, false)
		if e != nil {
			return e
		}
		for _, previous := range [][]byte{c.Plan, c.Observed} {
			if e = registrydb.RejectRegression(ctx, tx, previous, o.Attempt); e != nil {
				if !errors.Is(e, registrydb.ErrRegression) {
					return e
				}
				// A complete, independently validated but regressive response
				// is rejected, not a newer valid watermark. Preserve old
				// selected pins and clear only this proven-invalid attempt.
				if _, e = tx.ExecContext(ctx, "DELETE FROM catalog_member WHERE generation=?", o.Attempt); e != nil {
					return e
				}
				if _, e = tx.ExecContext(ctx, "DELETE FROM catalog_generation WHERE id=? AND sealed=0", o.Attempt); e != nil {
					return e
				}
				if e = queueV2ObservationRetirement(ctx, tx, o, anchor); e != nil {
					return e
				}
				if _, e = tx.ExecContext(ctx, "DELETE FROM catalog_observation WHERE path=? AND attempt=?", o.Path, o.Attempt); e != nil {
					return e
				}
				regressed = true
				return nil
			}
		}
		old, e := generationPinsV2(ctx, tx, c.Plan, id, true)
		if e != nil {
			return e
		}
		changed, e := comparePins(old, pins)
		if e != nil {
			return e
		}
		choosePlan := c.Plan == nil || c.Record.Ready || explicitRefresh
		claims := make([]registrydb.Claim, 0)
		// Track pin changes for existing not-started claims only when adopting a
		// new active plan; an interrupted earlier plan stays exact.
		type revisionClaim struct {
			c    registrydb.Claim
			body []byte
		}
		changes := []revisionClaim{}
		for _, p := range pins {
			path := filepath.Join(c.Record.Path, p.Strand)
			scope := v2Scope{c.Record.Repository, p.Strand, c.Record.Principal, c.Record.Authority, c.Record.Profile}
			body, e := json.Marshal(v2ReservedPin{Scope: scope, Pin: p})
			if e != nil {
				return e
			}
			existing, e := registrydb.ClaimsIn(ctx, tx, path)
			strand, err := registryUUID(p.Strand)
			if err != nil {
				return err
			}
			if e == nil {
				if !bytes.Equal(existing.Collection, id) || !bytes.Equal(existing.Strand, strand) {
					return ErrUnsafe
				}
				if choosePlan && existing.Phase == "RESERVED" {
					changes = append(changes, revisionClaim{existing, body})
				}
				continue
			}
			if !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			// Collection namespace already excludes other roots. Exact child path
			// and Strand identity are checked in the transaction.
			if e = registryPathFree(ctx, tx, path, id); e != nil {
				return e
			}
			wid, e := history.AllocateUUID()
			if e != nil {
				return e
			}
			claims = append(claims, registrydb.Claim{Path: path, Workspace: wid[:], Collection: id, Strand: strand, Phase: "RESERVED", Body: body})
		}
		digest, e := pinsDigestV2(pins)
		if e != nil {
			return e
		}
		if e = registrydb.SealGeneration(ctx, tx, o.Attempt, digest, len(pins)); e != nil {
			return e
		}
		quotaErr := v.preflight(uint64(len(claims))*65536, uint64(len(claims))*12)
		if quotaErr == nil {
			quotaErr = registrydb.ReserveClaimsLimit(ctx, tx, claims, limit)
		} else if errors.Is(quotaErr, history.ErrLimit) {
			quotaErr = registrydb.ErrLimit
		}
		if errors.Is(quotaErr, registrydb.ErrLimit) {
			// Durable verified new watermark, but no unreserved plan admitted.
			c.Observed = o.Attempt
			c.Record.CatalogBlocked = true
			c.Record.RefreshRequired = true
		} else if quotaErr != nil {
			return quotaErr
		} else {
			for _, change := range changes {
				result, e := tx.ExecContext(ctx, "UPDATE claim SET body=? WHERE path=? AND workspace=? AND phase='RESERVED'", change.body, change.c.Path, change.c.Workspace)
				if e != nil {
					return e
				}
				n, e := result.RowsAffected()
				if e != nil || n != 1 {
					return ErrUnsafe
				}
			}
			c.Observed = o.Attempt
			if choosePlan {
				c.Plan = o.Attempt
				c.Record.Ready = false
				c.Record.RefreshRequired = false
			} else if !changed {
				c.Record.RefreshRequired = false
			} else {
				c.Record.RefreshRequired = true
			}
		}
		if e = updateV2Collection(ctx, tx, c); e != nil {
			return e
		}
		if e = queueV2ObservationRetirement(ctx, tx, o, anchor); e != nil {
			return e
		}
		if e = registrydb.FinishObservation(ctx, tx, o.Path, o.Attempt); e != nil {
			return e
		}
		out = c
		return nil
	})
	if e == nil && regressed {
		return out, history.ErrIntegrity
	}
	return out, e
}

func guardV2CollectionSelection(ctx context.Context, v *registryV2, h CheckoutHost, q CheckoutSelection, authority string, init bool) (string, error) {
	if !validAbsolute(q.Root) {
		return "", ErrUnsafe
	}
	for path := q.Root; path != "/"; path = filepath.Dir(path) {
		c, e := v.collection(ctx, path)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return "", e
		}
		if init || path != filepath.Dir(q.Root) || c.Plan == nil || q.Repository != c.Record.Repository || q.Strand != filepath.Base(q.Root) || h.ProfileName != c.Record.Profile || h.Profile.PrincipalID != c.Record.Principal || !h.Profile.AllowsOriginal(c.Record.Authority) {
			return "", ErrUnsafe
		}
		id, e := registryUUID(q.Strand)
		if e != nil {
			return "", e
		}
		var valid int
		e = v.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_member m JOIN catalog_generation g ON g.id=m.generation WHERE m.generation=? AND m.strand=? AND g.sealed=1)", c.Plan, id).Scan(&valid)
		if e != nil || valid != 1 {
			return "", ErrUnsafe
		}
		root, e := collectionRoot(c.Record)
		if e != nil || h.WorkspaceParent != c.Record.Path || h.WorkspaceParentID != root {
			return "", ErrUnsafe
		}
		return c.Record.Authority, nil
	}
	var child string
	e := v.db.QueryRow(ctx, "SELECT path FROM collection WHERE path>=? AND path<? LIMIT 1", q.Root+"/", q.Root+"0").Scan(&child)
	if e == nil || !errors.Is(e, sql.ErrNoRows) {
		return "", ErrUnsafe
	}
	return authority, nil
}

func createCollectionRootV2(ctx context.Context, v *registryV2, record v2Collection, h CheckoutHost) (RootIdentity, error) {
	var zero RootIdentity
	c := &record.Record
	if record.Plan == nil || filepath.Dir(c.Path) != h.WorkspaceParent || c.Parent != rootRecord(h.WorkspaceParentID) {
		return zero, ErrUnsafe
	}
	if c.Root != nil {
		if e := v.verifyPhysical(ctx, c.Path, "collection", *c.Root); e != nil {
			return zero, e
		}
		return collectionRoot(*c)
	}
	parent, err := OpenRoot(h.WorkspaceParent, h.WorkspaceParentID)
	if err != nil {
		return zero, err
	}
	defer parent.Close()
	name := filepath.Base(c.Path)
	temp := "repo-" + c.ID
	staged, err := rootIfExists(v.root, temp)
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
			staged, err = mkdirGeneration(v.root, temp)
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
		if err = syncDir(v.root); err != nil {
			return zero, err
		}
		id := rootRecord(staged.id)
		c.Staged = &id
		if err = v.db.Write(ctx, func(tx *sql.Tx) error {
			if e := bindRegistryPhysical(ctx, tx, c.Path, "collection-staged", id); e != nil {
				return e
			}
			return updateV2Collection(ctx, tx, record)
		}); err != nil {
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
		if err = v.root.Check(); err != nil {
			return zero, err
		}
		if err = unix.Renameat2(v.root.fd, temp, parent.fd, name, unix.RENAME_NOREPLACE); err != nil {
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
	for _, r := range []*Root{live, parent, v.root} {
		if err = syncDir(r); err != nil {
			return zero, err
		}
	}
	c.Root = c.Staged
	c.Staged = nil
	if err = v.db.Write(ctx, func(tx *sql.Tx) error {
		result, e := tx.ExecContext(ctx, "UPDATE physical_binding SET kind='collection' WHERE path=? AND kind='collection-staged' AND device=? AND inode=? AND mount=?", c.Path, c.Root.Device, c.Root.Inode, c.Root.Mount)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			return ErrUnsafe
		}
		return updateV2Collection(ctx, tx, record)
	}); err != nil {
		return zero, err
	}
	return live.id, nil
}

func gcV2Catalog(ctx context.Context, v *registryV2, selected v2Collection) error {
	return v.db.Write(ctx, func(tx *sql.Tx) error {
		c, e := collectionV2In(ctx, tx, selected.Record.Path)
		if e != nil || c.Record.ID != selected.Record.ID || !bytes.Equal(c.Plan, selected.Plan) || !bytes.Equal(c.Observed, selected.Observed) {
			return ErrUnsafe
		}
		id, e := registryUUID(c.Record.ID)
		if e != nil {
			return e
		}
		if _, e = registrydb.ReadObservation(ctx, tx, c.Record.Path); !errors.Is(e, sql.ErrNoRows) {
			return ErrUnsafe
		}
		// The selected generations are immutable. No other collection can
		// reference them. The coordinator lock protects the active plan.
		old := "SELECT id FROM catalog_generation WHERE collection_id=? AND sealed=1 AND (? IS NULL OR id<>?) AND (? IS NULL OR id<>?)"
		args := []any{id, c.Plan, c.Plan, c.Observed, c.Observed}
		if _, e = tx.ExecContext(ctx, "DELETE FROM catalog_member WHERE generation IN ("+old+")", args...); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "DELETE FROM catalog_generation WHERE id IN ("+old+")", args...)
		return e
	})
}
