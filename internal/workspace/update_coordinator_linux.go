//go:build linux

package workspace

import (
	"context"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func readyCheckoutResult(ctx context.Context, d *RecordDir, live *Root) (CheckoutResult, error) {
	var zero CheckoutResult
	raw, err := d.ReadRecord()
	if err != nil {
		return zero, err
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Base == nil || s.Cleanup != nil {
		return zero, ErrUnsafe
	}
	base, err := readBase(ctx, d, s)
	if err != nil {
		return zero, err
	}
	scan, err := live.Scan(ctx, base, s.Carry, deferredBytes(s))
	if err != nil {
		return zero, err
	}
	dirty := len(scan.Changes) != 0
	seq, _ := parseDecimal(s.Base.Sequence)
	count, _ := parseDecimal(s.Base.Count)
	return CheckoutResult{
		Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand,
		Revision: s.Base.Revision, Sequence: seq, Manifest: s.Base.ManifestDigest,
		Authority: s.Authority, Principal: s.Principal, Count: count,
		Dirty: &dirty, Expansion: append([]string{}, scan.Expansion...),
	}, nil
}

// The caller has already checked the original registration, scope, profile
// and authority binding under the protected exclusive workspace lock.
func updateSelected(ctx context.Context, d *RecordDir, live *Root, s stateRecord, h CheckoutHost, q CheckoutSelection, fetch snapshotFetch, limit int, incremental ...incrementalFetch) (CheckoutResult, error) {
	var zero CheckoutResult
	if s.Base == nil || s.Restoring || s.Cleanup != nil && s.Cleanup.Kind == "restore" || s.CommitCleanup || s.RetiredPackage != nil || s.Pending != nil || s.Disposition != nil {
		return zero, ErrUnsafe
	}
	if err := guardRestoreStage(d); err != nil {
		return zero, err
	}
	if s.Cleanup != nil {
		if q.Revision != "" && q.Revision != s.Base.Revision {
			return zero, ErrUnsafe
		}
		if err := finishUpdateCleanup(ctx, d, s); err != nil {
			return zero, err
		}
		// Completion of a prior selected operation does not repin HEAD.
		return readyCheckoutResult(ctx, d, live)
	}
	if s.Phase == "READY" {
		recovered, err := recoverStagedUpdate(ctx, d, live, s, q.Revision)
		if err != nil {
			return zero, err
		}
		if !recovered {
			base, err := syncTarget(ctx, d, s, *s.Base)
			if err != nil {
				return zero, err
			}
			scan, err := live.Scan(ctx, base, s.Carry, deferredBytes(s))
			if err != nil {
				return zero, err
			}
			if len(scan.Changes) != 0 {
				return zero, ErrUnsafe
			}
			req := wire.SnapshotRequest{
				AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID,
				RepositoryID: s.Repository, StrandID: s.Strand, RevisionID: q.Revision,
			}
			s.checkedRequest(&req)
			var data wire.SnapshotData
			if len(incremental) == 1 && incremental[0] != nil {
				req.BaseManifest = s.Base.ManifestDigest
				reuse := make(map[binding.Digest][]byte, len(base))
				for _, f := range base {
					reuse[f.Entry.Content.Digest] = f.Bytes
				}
				data, err = incremental[0](ctx, h.Profile, s.Authority, req, h.StageDir, reuse)
			} else if len(incremental) == 0 {
				data, err = fetch(ctx, h.Profile, s.Authority, req, h.StageDir)
			} else {
				return zero, ErrUnsafe
			}
			if err != nil {
				return zero, err
			}
			m := data.Manifest
			if _, err := wire.EncodeSnapshotManifest(req, m); err != nil {
				return zero, err
			}
			target := make(map[string]store.File, len(m.Entries))
			wanted := map[string]bool{}
			for p, e := range m.Entries {
				b, ok := data.Contents[e.Content.Digest]
				if !ok || history.CheckContent(e.Content, b) != nil {
					return zero, history.ErrIntegrity
				}
				target[p] = store.File{Entry: e, Bytes: b}
				wanted[digestText(b)] = true
			}
			if len(wanted) != len(data.Contents) {
				return zero, history.ErrIntegrity
			}
			if s.Version == 2 {
				if err = s.acceptCheckedHead(m); err != nil {
					return zero, err
				}
				if err = localWriteInitial(d, s); err != nil {
					return zero, err
				}
			}
			if uuidText(m.Revision) == s.Base.Revision && updateRetired(s) == nil && s.DeferredRule == nil {
				ref, _, err := prepareBase(s, m.Revision, m.Sequence, m.Digest, target)
				if err != nil || ref.ManifestDigest != s.Base.ManifestDigest || ref.Sequence != s.Base.Sequence {
					return zero, history.ErrIntegrity
				}
				if len(base) != len(target) {
					return zero, history.ErrIntegrity
				}
				for p, f := range base {
					if t, ok := target[p]; !ok || f.Entry != t.Entry {
						return zero, history.ErrIntegrity
					}
				}
				scan, err := live.Scan(ctx, base, s.Carry, nil)
				if err != nil || len(scan.Changes) != 0 {
					return zero, ErrUnsafe
				}
				result, err := readyCheckoutResult(ctx, d, live)
				if err == nil {
					result.AlreadyUpToDate = q.Revision == "" && result.Dirty != nil && !*result.Dirty
				}
				return result, err
			}
			if err := beginUpdate(ctx, d, live, m.Revision, m.Sequence, m.Digest, target); err != nil {
				return zero, err
			}
		}
	} else if s.Phase == "MATERIALIZING" {
		_, stage, in, _, err := loadUpdate(ctx, d, live)
		if err != nil {
			return zero, err
		}
		stage.Close()
		if q.Revision != "" && q.Revision != in.Target.Revision {
			return zero, ErrUnsafe
		}
	} else {
		return zero, ErrUnsafe
	}
	done, err := resumeUpdate(ctx, d, live, limit)
	if err != nil {
		return zero, err
	}
	if !done {
		return zero, ErrUnsafe
	}
	return readyCheckoutResult(ctx, d, live)
}
