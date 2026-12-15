//go:build linux

package workspace

import (
	"context"
	"path/filepath"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
)

type collectionBatchCandidate struct {
	index       int
	observation *WorkspaceObservation
}

// Reopen the actual protected base under its shared lock. Existing checkout
// rechecks the same base and scope under its exclusive lock before applying.
func collectionBatchInput(ctx context.Context, v *registryV2, h CheckoutHost, c collectionRecord, candidate collectionBatchCandidate) (wire.BatchMember, map[binding.Digest][]byte, error) {
	p := c.Pins[candidate.index]
	m := wire.BatchMember{Operation: "batch_member", Request: wire.SnapshotRequest{AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: c.Repository, StrandID: p.Strand, RevisionID: p.Revision}, Sequence: p.Sequence}
	if candidate.observation == nil {
		return m, nil, nil
	}
	o := candidate.observation
	path := filepath.Join(c.Path, p.Strand)
	id, e := ObserveRoot(path)
	if e != nil {
		return m, nil, e
	}
	live, e := OpenRoot(path, id)
	if e != nil {
		return m, nil, e
	}
	defer live.Close()
	d, _, e := openRegisteredV2Slot(ctx, v, live, false)
	if e != nil {
		return m, nil, e
	}
	defer d.Close()
	raw, e := d.ReadRecord()
	if e != nil {
		return m, nil, e
	}
	s, e := decodeState(raw)
	if e != nil || s.Phase != "READY" || s.Base == nil || s.Pending != nil || s.Cleanup != nil || s.Repository != c.Repository || s.Strand != p.Strand || s.Authority != c.Authority || s.Principal != c.Principal || s.Base.Revision != o.Revision || s.Base.ManifestDigest != o.Manifest {
		return m, nil, ErrUnsafe
	}
	base, e := readBase(ctx, d, s)
	if e != nil {
		return m, nil, e
	}
	reuse := map[binding.Digest][]byte{}
	for _, f := range base {
		if f.Entry.Content.Length > history.MaxLiveBytes-m.BaseBytes {
			return m, nil, ErrUnsafe
		}
		m.BaseBytes += f.Entry.Content.Length
		reuse[f.Entry.Content.Digest] = f.Bytes
	}
	m.Request.BaseManifest = s.Base.ManifestDigest
	return m, reuse, nil
}

func applyCollectionBatch(ctx context.Context, h CheckoutHost, c collectionRecord, p collectionPin, b sshtransport.BatchResult) (CheckoutResult, error) {
	defer e4metrics.Start("collection_batch_apply_member").Done()
	q := CheckoutSelection{Root: filepath.Join(c.Path, p.Strand), Repository: c.Repository, Strand: p.Strand, Revision: p.Revision}
	used := false
	fetch := func(_ context.Context, profile sshtransport.Profile, origin string, request wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
		if used || !profile.AllowsOriginal(origin) || origin != c.Authority || profile.PrincipalID != c.Principal || request != b.Member.Request {
			return wire.SnapshotData{}, ErrUnsafe
		}
		used = true
		return b.Data, nil
	}
	inc := func(ctx context.Context, profile sshtransport.Profile, origin string, request wire.SnapshotRequest, stage string, reuse map[binding.Digest][]byte) (wire.SnapshotData, error) {
		return fetch(ctx, profile, origin, request, stage)
	}
	return checkoutSelected(ctx, h, q, fetch, -1, true, false, inc)
}

func materializeCollectionBatches(ctx context.Context, v *registryV2, h CheckoutHost, c collectionRecord, plan []byte, r *CollectionResult, standalone materializeMember) error {
	// Bounded candidate list. Only registered clean changed or unmaterialized
	// RESERVED slots are prefetched. Interrupted child intent uses exact
	// original standalone recovery without reinterpreting partial batch data.
	planDigest, e := pinsDigestV2(c.Pins)
	if e != nil || len(plan) != 16 {
		return ErrUnsafe
	}
	hBatch := wire.BatchHeader{Operation: "snapshot_batch_v1", Authority: h.Profile.AuthorityID, Activation: h.Profile.ActivationID, Principal: h.Profile.PrincipalID, Repository: c.Repository, Plan: fmtDigest(planDigest)}
	pending := []collectionBatchCandidate{}
	record := func(i int, g CheckoutResult, e error) error {
		p := c.Pins[i]
		if e != nil {
			r.Members[i].State = "BLOCKED"
			return e
		}
		if g.Revision != p.Revision || decimalText(g.Sequence) != p.Sequence || g.Repository != c.Repository || g.Strand != p.Strand || g.Authority != c.Authority || g.Principal != c.Principal || g.Dirty != nil && *g.Dirty {
			return history.ErrIntegrity
		}
		r.Updated++
		r.Members[i].Current = g.Revision
		r.Members[i].State = "READY"
		return nil
	}
	flush := func() error {
		for len(pending) > 0 {
			fetchSpan := e4metrics.Start("collection_batch_fetch")
			data, e := sshtransport.RunSnapshotBatch(ctx, h.Profile, c.Authority, h.StageDir, hBatch, len(pending), func(i int) (wire.BatchMember, map[binding.Digest][]byte, error) {
				return collectionBatchInput(ctx, v, h, c, pending[i])
			})
			fetchSpan.Done()
			if e != nil {
				return e
			}
			if len(data) == 0 || len(data) > len(pending) {
				return ErrUnsafe
			}
			r.BatchSessions++
			for j := range data {
				i := pending[j].index
				g, e := applyCollectionBatch(ctx, h, c, c.Pins[i], data[j])
				if e = record(i, g, e); e != nil {
					return e
				}
				data[j] = sshtransport.BatchResult{}
			}
			pending = pending[len(data):]
		}
		return nil
	}
	for i, p := range c.Pins {
		if e := ctx.Err(); e != nil {
			return e
		}
		target := filepath.Join(c.Path, p.Strand)
		o, e := v2ObserveMember(ctx, v, target)
		if e == nil {
			r.Members[i].Current = o.Revision
			if o.Repository != c.Repository || o.Strand != p.Strand || o.Authority != c.Authority || o.Principal != c.Principal || o.Dirty || o.Phase != "READY" || o.PendingKey != nil {
				r.Members[i].State = "BLOCKED"
				return ErrUnsafe
			}
			if o.Revision == p.Revision && o.Sequence == p.Sequence {
				r.Members[i].State = "READY"
				r.Skipped++
				continue
			}
			local, _ := parseDecimal(o.Sequence)
			remote, _ := parseDecimal(p.Sequence)
			if local >= remote {
				r.Members[i].State = "BLOCKED"
				r.RefreshRequired = true
				return ErrUnsafe
			}
			pending = append(pending, collectionBatchCandidate{i, &o})
		} else {
			claim, e := v.db.Claim(ctx, target)
			if e != nil {
				return e
			}
			if claim.Phase == "RESERVED" {
				pending = append(pending, collectionBatchCandidate{index: i})
			} else {
				if e = flush(); e != nil {
					return e
				}
				g, e := standalone(ctx, h, CheckoutSelection{Root: target, Repository: c.Repository, Strand: p.Strand, Revision: p.Revision})
				if e = record(i, g, e); e != nil {
					return e
				}
			}
		}
		if len(pending) == wire.MaxBatchMembers {
			if e = flush(); e != nil {
				return e
			}
		}
	}
	return flush()
}
